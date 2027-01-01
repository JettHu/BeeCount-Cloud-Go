package ops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

// Managed is provisioned by the operator. HTTP input never chooses paths,
// recipients, rclone commands or credentials.
type Managed struct{ Data, Dir, Recipient, Config, Aliases string }

func (m Managed) Enabled() bool { return m.Dir != "" && m.Recipient != "" }

var safeAlias = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}$")

func (m Managed) Allowed(name string) bool {
	return m.Config != "" && safeAlias.MatchString(name) && strings.Contains(","+m.Aliases+",", ","+name+",")
}
func (m Managed) private() error {
	if !m.Enabled() {
		return errors.New("backup storage not configured")
	}
	if e := os.MkdirAll(m.Dir, 0700); e != nil {
		return e
	}
	st, e := os.Lstat(m.Dir)
	if e != nil {
		return e
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("private directory required")
	}
	return nil
}
func (m Managed) Probe(ctx context.Context, alias string) error {
	if err := m.private(); err != nil {
		return err
	}
	if alias != "" {
		if !m.Allowed(alias) {
			return errors.New("unknown remote")
		}
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "rclone", "--config", m.Config, "lsd", alias+":", "--max-depth", "1").Run()
	}
	f, e := os.CreateTemp(m.Dir, ".probe-")
	if e != nil {
		return e
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

var archiveName = regexp.MustCompile(`^[0-9a-f-]{36}\.sqlite\.gz\.age$`)

func (m Managed) Create(ctx context.Context, name string) (string, int64, error) {
	if !archiveName.MatchString(name) {
		return "", 0, errors.New("invalid name")
	}
	if err := m.private(); err != nil {
		return "", 0, err
	}
	tmp, e := os.MkdirTemp(m.Dir, ".snapshot-")
	if e != nil {
		return "", 0, e
	}
	defer os.RemoveAll(tmp)
	if e = seal(ctx, filepath.Join(m.Data, store.Filename), m.Recipient, tmp); e != nil {
		return "", 0, e
	}
	src := filepath.Join(tmp, "sealed")
	sum, e := digest(src)
	if e != nil {
		return "", 0, e
	}
	st, e := os.Stat(src)
	if e != nil {
		return "", 0, e
	}
	return sum, st.Size(), os.Link(src, filepath.Join(m.Dir, name))
}
func (m Managed) Copy(ctx context.Context, name, alias, sum string) error {
	if !m.Allowed(alias) || !archiveName.MatchString(name) {
		return errors.New("invalid destination")
	}
	tmp, e := os.MkdirTemp(m.Dir, ".check-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	return (options{remote: alias, config: m.Config, instance: "managed"}).replicate(ctx, filepath.Join(m.Dir, name), tmp, sum)
}

// StageEncrypted never unwraps a private key or writes to the live database.
func (m Managed) StageEncrypted(ctx context.Context, name, alias, sum string) error {
	if !archiveName.MatchString(name) {
		return errors.New("invalid archive")
	}
	if e := m.private(); e != nil {
		return e
	}
	src, dst := filepath.Join(m.Dir, name), filepath.Join(m.Dir, "restore-"+name)
	if alias != "" {
		if !m.Allowed(alias) {
			return errors.New("remote unavailable")
		}
		tmp, e := os.MkdirTemp(m.Dir, ".retrieve-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		src = filepath.Join(tmp, "download")
		if e = exec.CommandContext(ctx, "rclone", "--config", m.Config, "copyto", alias+":BeeCount-Go-v1/managed/"+name, src).Run(); e != nil {
			return e
		}
	}
	if got, e := digest(src); e != nil || sum != got {
		return errors.New("archive verification failed")
	}
	if got, e := digest(dst); e == nil && got == sum {
		return nil
	}
	return os.Link(src, dst)
}
func (m Managed) Remove(name string, staged bool) error {
	if !archiveName.MatchString(name) || !m.Enabled() {
		return errors.New("invalid archive")
	}
	if staged {
		name = "restore-" + name
	}
	e := os.Remove(filepath.Join(m.Dir, name))
	if os.IsNotExist(e) {
		return nil
	}
	return e
}
