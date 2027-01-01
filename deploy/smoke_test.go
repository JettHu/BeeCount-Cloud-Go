package deploy

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Optional integration test. The simulated unit manager launches the actual staged executable.
func TestReleaseSmoke(t *testing.T) {
	bin := os.Getenv("BC_TEST_BINARY")
	if bin == "" {
		t.Skip("set BC_TEST_BINARY to a local build")
	}
	root, e := os.MkdirTemp("/tmp", "release-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(root)
	notify := filepath.Join(root, "notify")
	socket, e := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: notify, Net: "unixgram"})
	if e != nil {
		t.Fatal(e)
	}
	defer socket.Close()
	var cmd *exec.Cmd
	stop := func() {
		if cmd != nil {
			cmd.Process.Signal(syscall.SIGTERM)
			cmd.Wait()
			cmd = nil
		}
	}
	defer stop()
	data := filepath.Join(root, dirs[0])
	m := manager{root: root, binary: bin, account: func() (int, int, error) { return -1, -1, nil }}
	m.control = func(a ...string) (string, error) {
		if a[0] == "show" {
			if a[2] == "LoadState" {
				return "not-found", nil
			}
			if a[4] == api {
				return "active", nil
			}
			return "inactive", nil
		}
		if a[0] != "restart" {
			return "", nil
		}
		stop()
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		addr := l.Addr().String()
		l.Close()
		_, port, _ := net.SplitHostPort(addr)
		process := exec.Command(filepath.Join(m.home(), "current", "beecount-go"), "serve")
		process.Env = []string{"NOTIFY_SOCKET=" + notify, "CREDENTIALS_DIRECTORY=" + filepath.Join(root, "etc/beecount-go"), "DATA_DIR=" + data, "PORT=" + port}
		process.Stderr = os.Stderr
		if e = process.Start(); e != nil {
			t.Fatal(e)
		}
		cmd = process
		socket.SetReadDeadline(time.Now().Add(5 * time.Second))
		b := make([]byte, 128)
		n, e := socket.Read(b)
		if e != nil || string(b[:n]) != "READY=1" {
			t.Fatal("startup", e)
		}
		c := http.Client{Timeout: 3 * time.Second}
		resp, e := c.Get("http://" + addr + "/api/v1/version")
		if e != nil {
			t.Fatal(e)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		return "", nil
	}
	if e = os.MkdirAll(m.unit(""), 0755); e != nil {
		t.Fatal(e)
	}
	if e = m.run("install", "v1"); e != nil {
		t.Fatal(e)
	}
	m.control("restart", api)
	db := filepath.Join(data, "beecount.sqlite")
	first, e := os.Stat(db)
	if e != nil {
		t.Fatal(e)
	}
	if e = m.run("upgrade", "v2"); e != nil {
		t.Fatal(e)
	}
	if e = m.run("rollback"); e != nil {
		t.Fatal(e)
	}
	last, e := os.Stat(db)
	if e != nil || !os.SameFile(first, last) {
		t.Fatal("database replaced")
	}
}
