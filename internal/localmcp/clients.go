package localmcp

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Skill 不含服务密钥。服务地址仅在用户勾选时写入对应客户端的配置。
//
//go:embed disklanded/SKILL.md
var skill []byte

// 仅识别曾经发布的原版内容。兼容 Windows 换行，不忽略用户添加的任何文字或空格。
func skillStatus(data []byte) (installed, updateAvailable bool) {
	if data == nil {
		return false, false
	}
	lf := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	got := lf(data)
	if bytes.Equal(got, lf(skill)) {
		return true, false
	}
	// 首版内置 Skill，原文保存在 testdata/skill-v1.txt。
	const original = "a9f7994f0485b7718923c9f6791b2d96c97b5d5288c0862870b9d1d30f2de58a"
	if fmt.Sprintf("%x", sha256.Sum256(got)) == original {
		return true, true
	}
	return false, false
}

type Client struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	SkillPath       string `json:"skillPath"`
	SkillLabel      string `json:"skillLabel"`
	ConfigPath      string `json:"configPath"`
	Installed       bool   `json:"installed"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Configured      bool   `json:"configured"`
}

// 只接受内置客户端 ID，安装路径和服务地址均由后端决定。
func clientPaths() ([]Client, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	claude, claudeConfig := os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude.json")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	} else {
		claudeConfig = filepath.Join(claude, ".claude.json")
	}
	cursor := filepath.Join(home, ".cursor")
	target := func(id, name, dir, config string) Client {
		path := filepath.Join(dir, "skills", "disklanded", "SKILL.md")
		label := path
		if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
			label = filepath.Join("~", rel)
		}
		return Client{ID: id, Name: name, SkillPath: path, SkillLabel: label, ConfigPath: config}
	}
	return []Client{
		target("codex", "Codex", codex, filepath.Join(codex, "config.toml")),
		target("claude", "Claude Code", claude, claudeConfig),
		target("cursor", "Cursor", cursor, filepath.Join(cursor, "mcp.json")),
		target("agents", "通用 Agent Skills", filepath.Join(home, ".agents"), ""),
	}, nil
}

// 仅对已安装本 Skill 的客户端核对地址，不把客户端配置内容返回前端。
func (s *Service) Clients() ([]Client, error) {
	clients, err := clientPaths()
	if err != nil {
		return nil, err
	}
	endpoint := s.Status().URL
	for i, c := range clients {
		data, err := readRegular(c.SkillPath)
		if err != nil {
			continue
		}
		clients[i].Installed, clients[i].UpdateAvailable = skillStatus(data)
		if !clients[i].Installed {
			continue
		}
		if endpoint != "" && c.ConfigPath != "" {
			data, err := readRegular(c.ConfigPath)
			if err == nil && data != nil {
				next, err := clientConfig(c.ID, data, endpoint)
				clients[i].Configured = err == nil && bytes.Equal(data, next)
			}
		}
	}
	return clients, nil
}

func (s *Service) Install(id string, configure bool) error {
	clients, err := clientPaths()
	if err != nil {
		return err
	}
	for _, c := range clients {
		if c.ID != id {
			continue
		}
		var endpoint string
		if configure {
			if c.ConfigPath == "" {
				return errors.New("通用安装仅提供 Skill")
			}
			endpoint = s.Status().URL
			if endpoint == "" {
				return errors.New("请先开启服务，或取消勾选同时配置 MCP")
			}
		}
		return c.install(endpoint)
	}
	return errors.New("不支持的客户端")
}

func (c Client) install(endpoint string) error {
	// 先检查两个文件，遇到冲突时保留用户原有的 Skill 和配置。
	existing, err := readRegular(c.SkillPath)
	if err != nil {
		return err
	}
	installed, update := skillStatus(existing)
	if existing != nil && !installed {
		return fmt.Errorf("已存在不同内容的 Skill，未覆盖 %s", c.SkillPath)
	}
	var before, after []byte
	if endpoint != "" {
		before, err = readRegular(c.ConfigPath)
		if err != nil {
			return err
		}
		after, err = clientConfig(c.ID, before, endpoint)
		if err != nil {
			return fmt.Errorf("%w，请检查 %s 或仅安装 Skill", err, c.ConfigPath)
		}
	}
	if existing == nil {
		if err := createFile(c.SkillPath, skill); err != nil {
			return err
		}
	} else if update {
		if err := replaceFile(c.SkillPath, skill, existing); err != nil {
			return err
		}
	}
	if !bytes.Equal(before, after) {
		if before == nil {
			err = createFile(c.ConfigPath, after)
		} else {
			err = replaceFile(c.ConfigPath, after, before)
		}
		if err != nil {
			return fmt.Errorf("Skill 已安装，但 MCP 配置写入失败，请重试。%w", err)
		}
	}
	return nil
}

// 仅处理普通文件；文件不存在时返回 nil，已有空文件返回非 nil 的空切片。
func readRegular(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("请为客户端配置目录使用绝对路径")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("跳过链接或非普通文件 %s", path)
	}
	return os.ReadFile(path)
}

func createFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}
