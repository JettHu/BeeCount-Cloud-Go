package ops

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type options struct {
	data, store, recipient, instance, remote, config string
	keep                                             int
}

func digest(path string) (string, error) {
	if e := regular(path); e != nil {
		return "", e
	}
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), e
}
func (o options) replicate(ctx context.Context, file, dir, sum string) error {
	remote := o.remote + ":BeeCount-Go-v1/" + o.instance + "/" + filepath.Base(file)
	downloaded := filepath.Join(dir, "download")
	for _, args := range [][]string{{file, remote, "--immutable", "--checksum"}, {remote, downloaded}} {
		cmd := exec.CommandContext(ctx, "rclone", append([]string{"--config", o.config, "--retries", "3", "--transfers", "1", "copyto"}, args...)...)
		cmd.Stderr = os.Stderr
		if e := cmd.Run(); e != nil {
			return fmt.Errorf("rclone: %w", e)
		}
	}
	got, e := digest(downloaded)
	if e != nil {
		return e
	}
	if got != sum {
		return errors.New("remote checksum mismatch")
	}
	return nil
}

const suffix = ".sqlite.gz.age"

func (o options) create(ctx context.Context, now time.Time) error {
	valid := regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_-]*$")
	if o.keep < 2 || o.data == "" || o.store == "" || o.recipient == "" || !valid.MatchString(o.instance) || (o.remote == "") != (o.config == "") || o.remote != "" && !valid.MatchString(o.remote) {
		return errors.New("require data, store, recipient, safe instance, keep >= 2 and paired remote/config")
	}
	dir := filepath.Join(o.store, o.instance)
	for _, path := range []string{o.store, dir} {
		if e := os.MkdirAll(path, 0700); e != nil {
			return e
		}
		st, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return errors.New("backup directory must be private (0700)")
		}
	}
	lock, e := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return fmt.Errorf("backup locked: %w", e)
	}
	temp, e := os.MkdirTemp(dir, ".work-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(temp)
	name := now.Format(time.DateOnly) + suffix
	file := filepath.Join(dir, name)
	manifest := file + ".sha256"
	if _, e = os.Lstat(file); os.IsNotExist(e) {
		if e = seal(ctx, filepath.Join(o.data, store.Filename), o.recipient, temp); e != nil {
			return e
		}
		sealed := filepath.Join(temp, "sealed")
		sum, e := digest(sealed)
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(temp, "sum"), []byte(sum), 0600); e != nil {
			return e
		}
		if e = os.Rename(filepath.Join(temp, "sum"), manifest); e != nil {
			return e
		}
		if e = os.Link(sealed, file); e != nil {
			return e
		}
	} else if e != nil {
		return e
	}
	sum, e := digest(file)
	if e != nil {
		return e
	}
	if e = regular(manifest); e != nil {
		return e
	}
	raw, e := os.ReadFile(manifest)
	if e != nil || string(raw) != sum {
		return errors.New("local checksum mismatch")
	}
	if o.remote != "" {
		if e = o.replicate(ctx, file, temp, sum); e != nil {
			return e
		}
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	var files []string
	for _, entry := range entries {
		n := entry.Name()
		if _, e := time.Parse(time.DateOnly+suffix, n); e != nil || n > name {
			continue
		}
		p := filepath.Join(dir, n)
		if regular(p) == nil && regular(p+".sha256") == nil {
			files = append(files, p)
		}
	}
	for _, old := range files[:max(0, len(files)-o.keep)] {
		if e = os.Remove(old); e != nil {
			return e
		}
		if e = os.Remove(old + ".sha256"); e != nil {
			return e
		}
	}
	return nil
}
