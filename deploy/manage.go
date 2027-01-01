// Package deploy manages immutable, local systemd releases of this executable.
package deploy

import (
	"bytes"
	"crypto/rand"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

//go:embed *.service *.timer server.env.example backup.env.example
var assets embed.FS

const api = "beecount-go.service"
const job = "beecount-go-backup.service"

var units = []string{api, job, "beecount-go-backup.timer"}
var dirs = []string{"var/lib/beecount-go", "var/backups/beecount-go", "var/lib/beecount-go-remote"}
var versionID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$")

type manager struct {
	root, binary string
	control      func(...string) (string, error)
	account      func() (int, int, error)
}

func Run(args []string) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("requires Linux, systemd and root")
	}
	if st, e := os.Stat("/run/systemd/system"); e != nil || !st.IsDir() {
		return errors.New("systemd required")
	}
	bin, e := os.Executable()
	if e != nil {
		return e
	}
	syscall.Umask(0022)
	m := manager{"/", bin, func(a ...string) (string, error) {
		out, e := exec.Command("systemctl", a...).Output()
		if e != nil {
			return "", fmt.Errorf("systemctl %v: %w", a, e)
		}
		return strings.TrimSpace(string(out)), nil
	}, account}
	return m.run(args...)
}
func account() (int, int, error) {
	const name = "beecount-go"
	if _, e := user.Lookup(name); e == nil {
		return 0, 0, errors.New("account already exists")
	}
	if e := exec.Command("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/var/lib/beecount-go", "--shell", "/usr/sbin/nologin", name).Run(); e != nil {
		return 0, 0, e
	}
	u, e := user.Lookup(name)
	if e != nil {
		return 0, 0, e
	}
	uid, e := strconv.Atoi(u.Uid)
	if e != nil {
		return 0, 0, e
	}
	gid, e := strconv.Atoi(u.Gid)
	return uid, gid, e
}
func (m manager) home() string            { return filepath.Join(m.root, "opt/beecount-go") }
func (m manager) unit(name string) string { return filepath.Join(m.root, "etc/systemd/system", name) }
func unused(path string) error {
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		return fmt.Errorf("path unavailable: %s", path)
	}
	return nil
}
func (m manager) run(args ...string) error {
	if !(len(args) == 1 && args[0] == "rollback" || len(args) == 2 && (args[0] == "install" || args[0] == "upgrade") && versionID.MatchString(args[1])) {
		return errors.New("use install VERSION, upgrade VERSION or rollback")
	}
	if args[0] == "install" {
		return m.install(args[1])
	}
	lock, e := os.OpenFile(filepath.Join(m.home(), ".deploy.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return e
	}
	return m.change(args)
}
func (m manager) stage(version string) (string, error) {
	releases := filepath.Join(m.home(), "releases")
	dest := filepath.Join(releases, version)
	if e := unused(dest); e != nil {
		return "", e
	}
	tmp, e := os.MkdirTemp(releases, ".release-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(tmp)
	src, e := os.Open(m.binary)
	if e != nil {
		return "", e
	}
	defer src.Close()
	bin, e := os.OpenFile(filepath.Join(tmp, "beecount-go"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if e != nil {
		return "", e
	}
	_, e = io.Copy(bin, src)
	if e = errors.Join(e, bin.Close()); e != nil {
		return "", e
	}
	for _, n := range units {
		b, e := assets.ReadFile(n)
		if e != nil {
			return "", e
		}
		if e = os.WriteFile(filepath.Join(tmp, n), b, 0644); e != nil {
			return "", e
		}
	}
	if e = os.Chmod(tmp, 0755); e != nil {
		return "", e
	}
	return dest, os.Rename(tmp, dest)
}
func (m manager) install(version string) error {
	cfg := filepath.Join(m.root, "etc/beecount-go")
	for _, p := range []string{cfg, m.home()} {
		if e := unused(p); e != nil {
			return e
		}
	}
	for _, n := range dirs {
		if e := unused(filepath.Join(m.root, n)); e != nil {
			return e
		}
	}
	for _, n := range units {
		if e := unused(m.unit(n)); e != nil {
			return e
		}
		state, e := m.control("show", "-p", "LoadState", "--value", n)
		if e != nil {
			return e
		}
		if state != "not-found" {
			return errors.New("existing systemd unit: " + n)
		}
	}
	if e := os.MkdirAll(filepath.Dir(m.home()), 0755); e != nil {
		return e
	}
	if e := os.Mkdir(m.home(), 0755); e != nil {
		return e
	}
	if e := os.Mkdir(filepath.Join(m.home(), "releases"), 0755); e != nil {
		return e
	}
	release, e := m.stage(version)
	if e != nil {
		return e
	}
	uid, gid, e := m.account()
	if e != nil {
		os.RemoveAll(m.home())
		return e
	}
	if e = os.Mkdir(cfg, 0700); e != nil {
		return e
	}
	var key [48]byte
	rand.Read(key[:])
	if e = os.WriteFile(filepath.Join(cfg, "jwt"), fmt.Appendf(nil, "%x\n", key), 0600); e != nil {
		return e
	}
	for _, n := range []string{"server.env", "backup.env"} {
		b, e := assets.ReadFile(n + ".example")
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(cfg, n), b, 0600); e != nil {
			return e
		}
	}
	for _, n := range dirs {
		p := filepath.Join(m.root, n)
		if e = os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			return e
		}
		if e = os.Mkdir(p, 0700); e != nil {
			return e
		}
		if e = os.Chown(p, uid, gid); e != nil {
			return e
		}
	}
	return m.activate(release, false)
}
func (m manager) resolve(name string) (string, error) {
	p, e := os.Readlink(filepath.Join(m.home(), name))
	if e != nil {
		return "", e
	}
	if filepath.Dir(p) != filepath.Join(m.home(), "releases") || filepath.Clean(p) != p || !versionID.MatchString(filepath.Base(p)) {
		return "", errors.New("foreign release")
	}
	if st, e := os.Lstat(p); e != nil || !st.IsDir() {
		return "", errors.New("invalid release directory")
	}
	if st, e := os.Lstat(filepath.Join(p, "beecount-go")); e != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
		return "", errors.New("incomplete release")
	}
	return p, nil
}
func link(path, dest string) error {
	tmp, e := os.MkdirTemp(filepath.Dir(path), ".switch-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	p := filepath.Join(tmp, "link")
	if e = os.Symlink(dest, p); e != nil {
		return e
	}
	return os.Rename(p, path)
}
func (m manager) activate(release string, restart bool) error {
	dir, e := os.MkdirTemp(m.unit(""), ".units-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	for _, n := range units {
		b, e := os.ReadFile(filepath.Join(release, n))
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(dir, n), b, 0644); e != nil {
			return e
		}
	}
	if e = link(filepath.Join(m.home(), "current"), release); e != nil {
		return e
	}
	for _, n := range units {
		if e = os.Rename(filepath.Join(dir, n), m.unit(n)); e != nil {
			return e
		}
	}
	if _, e = m.control("daemon-reload"); e != nil {
		return e
	}
	if restart {
		if _, e = m.control("restart", api); e != nil {
			return e
		}
		_, e = m.control("is-active", "--quiet", api)
	}
	return e
}
func (m manager) change(args []string) error {
	old, e := m.resolve("current")
	if e != nil {
		return e
	}
	for _, n := range units {
		st, e := os.Lstat(m.unit(n))
		if e != nil || !st.Mode().IsRegular() {
			return errors.New("unmanaged unit")
		}
		live, e := os.ReadFile(m.unit(n))
		if e != nil {
			return e
		}
		original, e := os.ReadFile(filepath.Join(old, n))
		if e != nil || !bytes.Equal(original, live) {
			return errors.New("modified unit: " + n)
		}
	}
	state, e := m.control("show", "-p", "ActiveState", "--value", job)
	if e != nil {
		return e
	}
	if state != "inactive" && state != "failed" {
		return errors.New("backup in progress")
	}
	state, e = m.control("show", "-p", "ActiveState", "--value", api)
	if e != nil {
		return e
	}
	if state != "active" && state != "inactive" {
		return errors.New("unstable service")
	}
	var next string
	if args[0] == "rollback" {
		next, e = m.resolve("previous")
	} else {
		next, e = m.stage(args[1])
	}
	if e != nil {
		return e
	}
	active := state == "active"
	if e = m.activate(next, active); e == nil {
		e = link(filepath.Join(m.home(), "previous"), old)
	}
	if e != nil {
		if active {
			m.control("reset-failed", api)
		}
		if revert := m.activate(old, active); revert != nil {
			return errors.Join(e, fmt.Errorf("rollback failed: %w", revert))
		}
	}
	return e
}
