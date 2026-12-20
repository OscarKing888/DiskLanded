package localmcp

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testService(t *testing.T, read func() Snapshot) *Service {
	t.Helper()
	s := New("test", read)
	s.path = filepath.Join(t.TempDir(), "新占", "mcp.json")
	t.Cleanup(s.Close)
	return s
}

func TestServiceLifecycle(t *testing.T) {
	read := func() Snapshot { return Snapshot{} }
	s := testService(t, read)
	s.Restore()
	if status := s.Status(); status != (Status{}) {
		t.Fatalf("first run: %+v", status)
	}
	first := s.SetEnabled(true)
	if !first.Running || first.Error != "" || first.Port == 0 || !strings.HasPrefix(first.URL, "http://127.0.0.1:") {
		t.Fatalf("start: %+v", first)
	}
	if info, err := os.Stat(s.path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("settings permissions: %v %v", info, err)
	}
	if s.SetEnabled(true) != first {
		t.Fatal("repeated start changed endpoint")
	}
	other := testService(t, read)
	other.path = s.path
	other.Restore()
	if status := other.Status(); status.Running || status.URL != "" || status.Error == "" {
		t.Fatalf("port conflict: %+v", status)
	}
	s.Close()
	other.Restore()
	if other.Status() != first {
		t.Fatalf("did not restore address: %+v", other.Status())
	}
	if other.SetEnabled(false) != (Status{}) {
		t.Fatal("stop failed")
	}
	s.Restore()
	if s.Status() != (Status{}) {
		t.Fatal("restarted despite explicit stop")
	}
	if s.SetEnabled(true) != first {
		t.Fatal("address changed after manual restart")
	}
}

func TestServiceInvalidConfig(t *testing.T) {
	s := testService(t, func() Snapshot { return Snapshot{} })
	s.path = filepath.Join(t.TempDir(), "test.json")
	if err := os.WriteFile(s.path, []byte(`{"enabled":true,"port":55555,"key":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	s.Restore()
	if status := s.Status(); status.Running || status.Error == "" {
		t.Fatalf("accepted invalid configuration: %+v", status)
	}
}

func TestLocalAccess(t *testing.T) {
	s := testService(t, func() Snapshot { return Snapshot{} })
	status := s.SetEnabled(true)
	if !status.Running {
		t.Fatal(status.Error)
	}
	endpoint, err := url.Parse(status.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for _, tc := range []struct {
		path, host, origin string
		code               int
	}{
		{"/mcp", endpoint.Host, "", http.StatusNotFound},
		{endpoint.Path, "example.org", "", http.StatusForbidden},
		{endpoint.Path, endpoint.Host, "https://example.org", http.StatusForbidden},
		{endpoint.Path, endpoint.Host, "null", http.StatusForbidden},
		{endpoint.Path, endpoint.Host, "", http.StatusMethodNotAllowed},
	} {
		req, err := http.NewRequest(http.MethodGet, "http://"+endpoint.Host+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = tc.host
		req.Header.Set("Accept", "text/event-stream")
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.code {
			t.Errorf("host %s origin %s: got %d, want %d", tc.host, tc.origin, resp.StatusCode, tc.code)
		}
	}
}
