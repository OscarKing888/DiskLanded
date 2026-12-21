package localmcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var (
	errConflict = errors.New("已有不同的 disklanded 服务配置，未覆盖")
	errFormat   = errors.New("无法安全合并现有配置，未覆盖")
)

// 只追加指定服务，保留其他设置、注释和数值精度，不在错误消息中带出配置内容。
func clientConfig(id string, original []byte, endpoint string) ([]byte, error) {
	if id == "codex" {
		return codexConfig(original, endpoint)
	}
	data := original
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}\n")
	}
	root := gjson.ParseBytes(data)
	if !json.Valid(data) || !root.IsObject() {
		return nil, errFormat
	}
	servers := root.Get("mcpServers")
	if servers.Exists() && !servers.IsObject() {
		return nil, errFormat
	}
	if existing := servers.Get("disklanded"); existing.Exists() {
		kind := existing.Get("type")
		if existing.Get("url").String() == endpoint && !existing.Get("command").Exists() &&
			(kind.String() == "http" || id == "cursor" && !kind.Exists()) {
			return original, nil
		}
		return nil, errConflict
	}
	server := map[string]string{"url": endpoint}
	if id == "claude" {
		server["type"] = "http"
	}
	updated, err := sjson.SetBytes(data, "mcpServers.disklanded", server)
	if err != nil || !json.Valid(updated) || gjson.GetBytes(updated, "mcpServers.disklanded.url").String() != endpoint {
		return nil, errFormat
	}
	return updated, nil
}

func codexConfig(original []byte, endpoint string) ([]byte, error) {
	var config map[string]any
	if err := toml.Unmarshal(original, &config); err != nil {
		return nil, errFormat
	}
	servers, _ := config["mcp_servers"].(map[string]any)
	if existing, ok := servers["disklanded"]; ok {
		entry, _ := existing.(map[string]any)
		if entry["url"] == endpoint && entry["command"] == nil && entry["enabled"] != false {
			return original, nil
		}
		return nil, errConflict
	}
	added := fmt.Sprintf("[mcp_servers.disklanded]\nurl = %q\n", endpoint)
	if len(original) > 0 {
		added = "\n" + added
	}
	if bytes.Contains(original, []byte("\r\n")) {
		added = string(bytes.ReplaceAll([]byte(added), []byte("\n"), []byte("\r\n")))
	}
	updated := append(bytes.Clone(original), added...)
	// 内联表等 TOML 写法可能不允许追加子表，必须在写盘前再次验证。
	var check map[string]any
	if err := toml.Unmarshal(updated, &check); err != nil {
		return nil, errFormat
	}
	return updated, nil
}

// 在同一目录完成临时写入。替换配置或 Skill 前再核对一次，避免丢失并发修改。
func replaceFile(path string, data, before []byte) error {
	dir := filepath.Dir(path)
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
	if before != nil {
		current, err := readRegular(path)
		if err != nil {
			return err
		}
		if current == nil || !bytes.Equal(current, before) {
			return fmt.Errorf("文件已发生变化，未覆盖 %s", path)
		}
	}
	return os.Rename(tmp.Name(), path)
}
