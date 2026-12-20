package localmcp

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// Status 仅在监听成功后提供可用地址，不向客户端公布配置文件路径。
type Status struct {
	Running bool   `json:"running"`
	Port    int    `json:"port"`
	URL     string `json:"url"`
	Error   string `json:"error"`
}

type settings struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Key     string `json:"key"`
}

type Service struct {
	mu      sync.Mutex
	path    string
	handler http.Handler
	server  *http.Server
	status  Status
}

func New(version string, read func() Snapshot) *Service {
	return &Service{handler: toolsHandler(version, read)}
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Service) load() (settings, error) {
	if s.path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return settings{}, err
		}
		s.path = filepath.Join(dir, "DiskLanded", "mcp.json")
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return settings{}, nil
	}
	if err != nil {
		return settings{}, err
	}
	var cfg settings
	if json.Unmarshal(data, &cfg) != nil || cfg.Port < 1 || cfg.Port > 65535 ||
		!regexp.MustCompile(`^[A-Z2-7]{26,64}$`).MatchString(cfg.Key) {
		return settings{}, fmt.Errorf("MCP 配置无效，请检查 %s", s.path)
	}
	return cfg, nil
}

func (s *Service) save(cfg settings) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mcp-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// Restore 在应用启动时恢复用户的开关选择；首次运行不监听端口。
func (s *Service) Restore() {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.load()
	if err != nil {
		s.status = Status{Error: err.Error()}
	} else if cfg.Enabled {
		s.start(cfg)
	}
}

func (s *Service) SetEnabled(enabled bool) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !enabled {
		s.stop()
	}
	cfg, err := s.load()
	if err != nil {
		s.status.Error = err.Error()
	} else if enabled {
		s.start(cfg)
	} else if cfg.Enabled {
		cfg.Enabled = false
		if err := s.save(cfg); err != nil {
			s.status.Error = "本次已停止，但无法保存开关：" + err.Error()
		}
	}
	return s.status
}

// 首次由系统分配空闲端口，之后固定使用同一地址，以免已安装的客户端连到过期地址。
func (s *Service) start(cfg settings) {
	if s.server != nil {
		return
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)))
	if err != nil {
		s.status = Status{Error: fmt.Sprintf("无法监听本机端口 %d，请检查端口占用后重试。%v", cfg.Port, err)}
		return
	}
	if !cfg.Enabled {
		if cfg.Key == "" {
			cfg.Key = rand.Text()
		}
		cfg.Port = listener.Addr().(*net.TCPAddr).Port
		cfg.Enabled = true
		if err := s.save(cfg); err != nil {
			listener.Close()
			s.status = Status{Error: "无法保存 MCP 配置：" + err.Error()}
			return
		}
	}
	host := listener.Addr().String()
	path := "/" + cfg.Key + "/mcp"
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 限定 Host 和来源，拒绝跨站访问；随机路径仅交给用户选择的本机客户端。
			if r.Host != host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+host) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			if r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			s.handler.ServeHTTP(w, r)
		}),
	}
	s.server = server
	s.status = Status{Running: true, Port: cfg.Port, URL: "http://" + host + path}
	go func() {
		err := server.Serve(listener)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.server == server {
			s.server = nil
			s.status = Status{Error: "MCP 服务中断：" + err.Error()}
		}
	}()
}

func (s *Service) stop() {
	if s.server != nil {
		s.server.Close()
		s.server = nil
	}
	s.status = Status{}
}

// Close 仅在退出时释放端口，不改变下次启动的设置。
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop()
}
