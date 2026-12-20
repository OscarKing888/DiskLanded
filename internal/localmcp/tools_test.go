package localmcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"disklanded/internal/scan"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 使用真实 HTTP 客户端完成握手、工具发现和调用，验证客户端看到的结构和参数校验。
func TestSnapshotTools(t *testing.T) {
	var snapshot atomic.Pointer[Snapshot]
	snapshot.Store(&Snapshot{})
	s := testService(t, func() Snapshot { return *snapshot.Load() })
	status := s.SetEnabled(true)
	if !status.Running {
		t.Fatal(status.Error)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: status.URL, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 4 {
		t.Fatalf("unexpected tools: %v", list.Tools)
	}
	for _, tool := range list.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("not read-only: %s", tool.Name)
		}
	}
	call := func(name string, args map[string]any, dst any) {
		t.Helper()
		resp, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if dst == nil {
			if err == nil && !resp.IsError {
				t.Errorf("%s accepted invalid call: %v", name, args)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if resp.IsError || len(resp.Content) == 0 || resp.StructuredContent == nil {
			t.Fatalf("%s: %v", name, resp.GetError())
		}
		data, err := json.Marshal(resp.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, dst); err != nil {
			t.Fatal(err)
		}
	}
	var info summary
	call("scan_summary", nil, &info)
	if info.HasResult || info.Scanning || info.FileFloor != scan.FileFloor {
		t.Fatal(info)
	}
	call("list_directories", nil, nil)
	snapshot.Store(&Snapshot{Scanning: true})
	call("scan_summary", nil, &info)
	if !info.Scanning {
		t.Fatal(info)
	}
	call("recent_files", nil, nil)

	root := t.TempDir()
	sub := filepath.Join(root, "子目录")
	newest := filepath.Join(root, "新.bin")
	oldest := filepath.Join(sub, "旧.bin")
	now := time.Now()
	snapshot.Store(&Snapshot{Restored: true, Skipped: 2, Result: &scan.Result{
		Roots: []string{root}, Walked: 4, Canceled: true, Started: now, Failed: 1,
		Dirs:  []scan.DirRec{{Path: root, Alloc: 9000000}, {Path: sub, Alloc: 7000000}},
		Files: []scan.FileRec{{Path: newest, Alloc: 2000000, Appeared: now.Unix()}, {Path: oldest, Alloc: 7000000, Appeared: now.Add(-72 * time.Hour).Unix()}},
	}})
	call("scan_summary", nil, &info)
	if info.Scanning || !info.HasResult || !info.Canceled || !info.Restored || info.Failed != 3 || info.Walked != 4 || info.Roots[0] != root {
		t.Fatal(info)
	}
	var dirs matches[scan.DirRow]
	call("list_directories", map[string]any{"limit": 1}, &dirs)
	if dirs.Total != 2 || len(dirs.Rows) != 1 || dirs.Rows[0].Path != root {
		t.Fatal(dirs)
	}
	var files matches[scan.FileRow]
	call("recent_files", map[string]any{"days": 1}, &files)
	if files.Total != 1 || files.Rows[0].Path != newest {
		t.Fatal(files)
	}
	call("recent_files", map[string]any{"minBytes": 3000000}, &files)
	if files.Total != 1 || files.Rows[0].Path != oldest {
		t.Fatal(files)
	}
	call("directory_files", map[string]any{"path": root, "limit": 1}, &files)
	if files.Total != 2 || len(files.Rows) != 1 || files.Rows[0].Path != oldest {
		t.Fatal(files)
	}
	call("directory_files", map[string]any{"path": newest}, nil)
	call("directory_files", map[string]any{"path": filepath.Dir(root)}, nil)
	call("recent_files", map[string]any{"offset": 1, "limit": 1}, &files)
	if files.Total != 2 || len(files.Rows) != 1 || files.Rows[0].Path != oldest {
		t.Fatalf("second page: %+v", files)
	}
	call("recent_files", map[string]any{"offset": 2}, &files)
	if files.Total != 2 || files.Rows == nil || len(files.Rows) != 0 {
		t.Fatalf("past end: %+v", files)
	}
	call("recent_files", map[string]any{"offset": -1}, nil)
	call("recent_files", map[string]any{"days": 36501}, nil)
	call("recent_files", map[string]any{"days": 0}, nil)
	call("list_directories", map[string]any{"minBytes": -1}, nil)
	call("list_directories", map[string]any{"limit": 0}, nil)
	call("list_directories", map[string]any{"limit": 101}, nil)
}
