package scan

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestScanWithoutWriteAttributes(t *testing.T) {
	root := resolved(t, t.TempDir())
	file := filepath.Join(root, "listed.bin")
	write(t, file, 2_000_000)
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	sid := "*" + u.Uid
	if out, err := exec.Command("icacls", root, "/deny", sid+":(WA)").CombinedOutput(); err != nil {
		t.Fatalf("deny write attributes: %v %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("icacls", root, "/remove:d", sid).CombinedOutput(); err != nil {
			t.Errorf("restore ACL: %v %s", err, out)
		}
	})

	r := run(t, root)
	if r.Failed != 0 || len(r.Files) != 1 || r.Files[0].Path != file {
		t.Fatalf("files = %v, failures = %v", r.Files, r.FailSamples)
	}
}

// denyAccess adds a deny ACE for the current user so listing the directory
// fails with ERROR_ACCESS_DENIED.
func denyAccess(t *testing.T, p string) func() {
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("icacls", p, "/deny", "*"+u.Uid+":(OI)(CI)(RX)").CombinedOutput()
	if err != nil {
		t.Fatalf("icacls deny: %v %s", err, out)
	}
	return func() {
		exec.Command("icacls", p, "/remove:d", "*"+u.Uid).Run()
		os.RemoveAll(p)
	}
}

func times(t *testing.T, p string) [2]time.Time {
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	d := fi.Sys().(*syscall.Win32FileAttributeData)
	return [2]time.Time{time.Unix(0, d.LastAccessTime.Nanoseconds()), time.Unix(0, d.LastWriteTime.Nanoseconds())}
}
