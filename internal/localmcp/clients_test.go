package localmcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func testHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "临时 用户")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return home
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInstallClients(t *testing.T) {
	home := testHome(t)
	s := testService(t, func() Snapshot { return Snapshot{} })
	if err := s.Install("../test", false); err == nil {
		t.Fatal("accepted arbitrary path")
	}
	if err := s.Install("codex", true); err == nil {
		t.Fatal("configured inactive service")
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("unexpected writes before install")
	}
	if err := s.Install("agents", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("agents", true); err == nil {
		t.Fatal("generic target accepted MCP settings")
	}
	if err := s.Install("codex", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatal("skill-only install wrote config")
	}
	status := s.SetEnabled(true)
	if !status.Running {
		t.Fatal(status.Error)
	}

	for _, tc := range []struct{ id, config, initial string }{
		{"codex", filepath.Join(".codex", "config.toml"), "# 注释\r\n[mcp_servers.other]\r\ncommand = 'my-tool'\r\n"},
		{"claude", ".claude.json", `{"other":9007199254740993,"mcpServers":{"other":{"type":"stdio","command":"my-tool"}}}`},
		{"cursor", filepath.Join(".cursor", "mcp.json"), `{"other":9007199254740993,"mcpServers":{"other":{"command":"my-tool"}}}`},
	} {
		path := filepath.Join(home, tc.config)
		if err := createFile(path, []byte(tc.initial)); err != nil {
			t.Fatal(err)
		}
		if err := s.Install(tc.id, true); err != nil {
			t.Fatal(err)
		}
		first := readTestFile(t, path)
		if err := s.Install(tc.id, true); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, readTestFile(t, path)) {
			t.Fatalf("%s duplicate write", tc.id)
		}
		if tc.id == "codex" {
			var config struct {
				Servers map[string]struct{ URL, Command string } `toml:"mcp_servers"`
			}
			if err := toml.Unmarshal(first, &config); err != nil || !bytes.HasPrefix(first, []byte(tc.initial)) || config.Servers["other"].Command != "my-tool" || config.Servers["disklanded"].URL != status.URL {
				t.Fatalf("bad TOML: %s %v", first, err)
			}
		} else {
			var config struct {
				Other      int64
				MCPServers map[string]struct{ Type, URL, Command string }
			}
			if err := json.Unmarshal(first, &config); err != nil || config.Other != 9007199254740993 || config.MCPServers["other"].Command != "my-tool" || config.MCPServers["disklanded"].URL != status.URL || tc.id == "claude" && config.MCPServers["disklanded"].Type != "http" {
				t.Fatalf("bad JSON: %s %v", first, err)
			}
		}
	}
	clients, err := s.Clients()
	if err != nil || len(clients) != 4 {
		t.Fatalf("clients: %v %v", clients, err)
	}
	for _, c := range clients {
		wantPath := filepath.Join(home, "."+c.ID, "skills", "disklanded", "SKILL.md")
		if c.SkillPath != wantPath || !c.Installed || c.UpdateAvailable || c.Configured != (c.ID != "agents") {
			t.Errorf("client: %+v", c)
		}
		got := readTestFile(t, wantPath)
		if !bytes.Equal(got, skill) || bytes.Contains(got, []byte(status.URL)) {
			t.Errorf("unexpected skill for %s", c.ID)
		}
	}
}

func TestUpdateOriginalSkill(t *testing.T) {
	home := testHome(t)
	s := testService(t, func() Snapshot { return Snapshot{} })
	status := s.SetEnabled(true)
	if !status.Running {
		t.Fatal(status.Error)
	}
	old := readTestFile(t, filepath.Join("testdata", "skill-v1.txt"))
	old = bytes.ReplaceAll(old, []byte("\r\n"), []byte("\n"))
	for _, id := range []string{"codex", "claude", "cursor", "agents"} {
		if err := s.Install(id, id != "agents"); err != nil {
			t.Fatal(err)
		}
	}
	clients, err := s.Clients()
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range clients {
		content := old
		if i%2 == 1 {
			content = bytes.ReplaceAll(old, []byte("\n"), []byte("\r\n"))
		}
		if err := os.WriteFile(c.SkillPath, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	clients, err = s.Clients()
	if err != nil || len(clients) != 4 {
		t.Fatalf("clients: %v %v", clients, err)
	}
	for _, c := range clients {
		if !c.Installed || !c.UpdateAvailable || c.Configured != (c.ID != "agents") {
			t.Fatalf("old skill not offered for update: %+v", c)
		}
		var before []byte
		if c.ConfigPath != "" {
			before = readTestFile(t, c.ConfigPath)
		}
		if err := s.Install(c.ID, c.ConfigPath != ""); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(readTestFile(t, c.SkillPath), skill) {
			t.Fatalf("failed to update %s", c.ID)
		}
		if before != nil && !bytes.Equal(readTestFile(t, c.ConfigPath), before) {
			t.Fatalf("unexpected configuration change: %s", c.ID)
		}
	}
	// 从显示更新按钮到用户点击期间，即使原版只被改动一个空格也要保留。
	path := filepath.Join(home, ".codex", "skills", "disklanded", "SKILL.md")
	custom := append(old, ' ')
	if err := os.WriteFile(path, custom, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("codex", false); err == nil || !bytes.Equal(readTestFile(t, path), custom) {
		t.Fatal("replaced customized legacy skill")
	}
}

func TestUpdateSkillWithConflictingServer(t *testing.T) {
	home := testHome(t)
	s := testService(t, func() Snapshot { return Snapshot{} })
	if status := s.SetEnabled(true); !status.Running {
		t.Fatal(status.Error)
	}
	path := filepath.Join(home, ".cursor", "skills", "disklanded", "SKILL.md")
	old := readTestFile(t, filepath.Join("testdata", "skill-v1.txt"))
	if err := createFile(path, old); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, ".cursor", "mcp.json")
	content := []byte(`{"mcpServers":{"disklanded":{"command":"other"}}}`)
	if err := createFile(config, content); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("cursor", true); !errors.Is(err, errConflict) || !bytes.Equal(readTestFile(t, path), old) {
		t.Fatal("updated skill despite conflict")
	}
	if err := s.Install("cursor", false); err != nil || !bytes.Equal(readTestFile(t, path), skill) || !bytes.Equal(readTestFile(t, config), content) {
		t.Fatalf("skill-only update: %v", err)
	}
}

func TestCustomClientDirsAndNewConfigs(t *testing.T) {
	home := testHome(t)
	dir := filepath.Join(home, "custom 目录")
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	s := testService(t, func() Snapshot { return Snapshot{} })
	status := s.SetEnabled(true)
	if !status.Running {
		t.Fatal(status.Error)
	}
	for _, id := range []string{"codex", "claude", "cursor"} {
		if err := s.Install(id, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(dir, "codex", "config.toml"), filepath.Join(dir, "claude", ".claude.json"), filepath.Join(home, ".cursor", "mcp.json")} {
		if !bytes.Contains(readTestFile(t, path), []byte(status.URL)) {
			t.Errorf("no service URL in %s", path)
		}
	}
	for _, id := range []string{"codex", "claude"} {
		if got := readTestFile(t, filepath.Join(dir, id, "skills", "disklanded", "SKILL.md")); !bytes.Equal(got, skill) {
			t.Error("wrong skill")
		}
	}
}

func TestInstallPreservesConflicts(t *testing.T) {
	home := testHome(t)
	s := testService(t, func() Snapshot { return Snapshot{} })
	if status := s.SetEnabled(true); !status.Running {
		t.Fatal(status.Error)
	}
	custom := filepath.Join(home, ".claude", "skills", "disklanded", "SKILL.md")
	if err := createFile(custom, []byte("custom")); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("claude", true); err == nil || string(readTestFile(t, custom)) != "custom" {
		t.Fatal("overwrote skill")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected config")
	}
	config := filepath.Join(home, ".cursor", "mcp.json")
	content := []byte(`{"mcpServers":{"disklanded":{"command":"other"}}}`)
	if err := createFile(config, content); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("cursor", true); !errors.Is(err, errConflict) || !bytes.Equal(readTestFile(t, config), content) {
		t.Fatal("overwrote conflict")
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor", "skills")); !os.IsNotExist(err) {
		t.Fatal("created skill despite conflict")
	}
	if err := replaceFile(config, []byte("new"), []byte("stale")); err == nil || !bytes.Equal(readTestFile(t, config), content) {
		t.Fatal("overwrote concurrent change")
	}

	for _, tc := range []struct{ id, raw string }{
		{"codex", "["}, {"codex", "mcp_servers = 1"}, {"codex", "[mcp_servers.disklanded]\nurl='other'"},
		{"cursor", `{"mcpServers":[]}`}, {"claude", `{"mcpServers":null}`}, {"cursor", "[]"}, {"claude", "invalid"},
	} {
		if _, err := clientConfig(tc.id, []byte(tc.raw), "http://127.0.0.1:12345/test/mcp"); err == nil {
			t.Errorf("accepted %q", tc.raw)
		}
	}
}
