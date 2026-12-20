// Package localmcp 将当前扫描快照以只读工具提供给本机的 MCP 客户端。
package localmcp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"disklanded/internal/scan"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Snapshot 与界面共享不可变结果。每次调用重新取快照，避免扫描或回收后继续返回旧文件。
type Snapshot struct {
	Result   *scan.Result
	Scanning bool
	Restored bool
	Skipped  int
}

type summary struct {
	Scanning  bool     `json:"scanning"`
	HasResult bool     `json:"hasResult"`
	Restored  bool     `json:"restored"`
	Roots     []string `json:"roots,omitempty"`
	Started   string   `json:"started,omitempty"`
	Canceled  bool     `json:"canceled"`
	Walked    int64    `json:"walked"`
	Failed    int64    `json:"failed"`
	FileFloor int64    `json:"fileFloor"`
}

type Filter struct {
	MinBytes int64 `json:"minBytes,omitempty" jsonschema:"最小分配大小（字节），默认目录 0、文件 1000000"`
	Limit    *int  `json:"limit,omitempty" jsonschema:"最多返回 1 至 100 条，默认 20"`
}

type recentFilter struct {
	Filter
	Offset int  `json:"offset,omitempty" jsonschema:"跳过的匹配条数，默认 0。翻页时加上上一页返回的行数，直到达到 total"`
	Days   *int `json:"days,omitempty" jsonschema:"最近 1 至 36500 天，默认 60"`
}

type directoryFilter struct {
	Filter
	Path string `json:"path" jsonschema:"扫描结果中目录的完整路径"`
}

type matches[T any] struct {
	Rows  []T `json:"rows"`
	Total int `json:"total"`
}

func (f Filter) validate(s Snapshot) (int, error) {
	if s.Scanning {
		return 0, errors.New("扫描进行中，请等待完成")
	}
	if s.Result == nil {
		return 0, errors.New("请先在新占界面扫描目录")
	}
	limit := 20
	if f.Limit != nil {
		limit = *f.Limit
	}
	if limit < 1 || limit > 100 || f.MinBytes < 0 {
		return 0, errors.New("limit 须为 1 至 100，minBytes 不能为负数")
	}
	return limit, nil
}

func readOnly(name, description string) *mcp.Tool {
	return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: true, OpenWorldHint: new(false),
	}}
}

func toolsHandler(version string, read func() Snapshot) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "disklanded", Version: version}, nil)
	mcp.AddTool(server, readOnly("scan_summary", "查看新占扫描状态、快照时间、范围和跳过数量，文件下限单位为字节。"),
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, summary, error) {
			s := read()
			out := summary{Scanning: s.Scanning, HasResult: s.Result != nil, Restored: s.Restored, FileFloor: scan.FileFloor}
			if r := s.Result; r != nil {
				out.Roots, out.Started = r.Roots, r.Started.Format(time.RFC3339)
				out.Canceled, out.Walked, out.Failed = r.Canceled, r.Walked, r.Failed+int64(s.Skipped)
			}
			return nil, out, nil
		})
	mcp.AddTool(server, readOnly("list_directories", "查询扫描快照中的目录，按分配字节数降序。父目录已包含子目录，不能相加。"),
		func(_ context.Context, _ *mcp.CallToolRequest, f Filter) (*mcp.CallToolResult, matches[scan.DirRow], error) {
			s := read()
			limit, err := f.validate(s)
			if err != nil {
				return nil, matches[scan.DirRow]{}, err
			}
			rows, total := s.Result.QueryDirs(f.MinBytes, limit)
			return nil, matches[scan.DirRow]{rows, total}, nil
		})
	mcp.AddTool(server, readOnly("recent_files", "按出现日期从新到旧查询近期大文件，大小为字节，时间为 Unix 秒。appearedIsMtime 为真时使用修改时间。"),
		func(_ context.Context, _ *mcp.CallToolRequest, f recentFilter) (*mcp.CallToolResult, matches[scan.FileRow], error) {
			s := read()
			limit, err := f.validate(s)
			if err != nil {
				return nil, matches[scan.FileRow]{}, err
			}
			days := 60
			if f.Days != nil {
				days = *f.Days
			}
			if days < 1 || days > 36500 {
				return nil, matches[scan.FileRow]{}, errors.New("days 须为 1 至 36500")
			}
			if f.Offset < 0 {
				return nil, matches[scan.FileRow]{}, errors.New("offset 不能为负数")
			}
			since := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
			rows, total := s.Result.QueryFilesPage(max(f.MinBytes, scan.FileFloor), since, f.Offset, limit)
			return nil, matches[scan.FileRow]{rows, total}, nil
		})
	mcp.AddTool(server, readOnly("directory_files", "查询已扫描目录下各层级的大文件，按分配字节数降序，时间为 Unix 秒。"),
		func(_ context.Context, _ *mcp.CallToolRequest, f directoryFilter) (*mcp.CallToolResult, matches[scan.FileRow], error) {
			s := read()
			limit, err := f.validate(s)
			if err != nil {
				return nil, matches[scan.FileRow]{}, err
			}
			if dir, ok := s.Result.Contains(f.Path); !ok || !dir {
				return nil, matches[scan.FileRow]{}, errors.New("path 必须是扫描结果中的目录")
			}
			rows, total := s.Result.QueryFilesUnder(f.Path, max(f.MinBytes, scan.FileFloor), limit)
			return nil, matches[scan.FileRow]{rows, total}, nil
		})
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 64 << 10})
}
