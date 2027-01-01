package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceSettings(t *testing.T) {
	for _, k := range []string{"TEST_LOOPBACK", "BC_BIND", "BC_TLS_CERT", "BC_TLS_KEY", "BC_ALLOW_REGISTRATION", "BC_SERVICE_TLS"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	t.Setenv("PORT", "18080")
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if _, e := settings(); e == nil {
		t.Fatal("missing key accepted")
	}
	check(os.WriteFile(filepath.Join(dir, "jwt"), []byte(strings.Repeat("x", 64)+"\n"), 0600))
	cfg, e := settings()
	check(e)
	if cfg.addr != "127.0.0.1:18080" || len(cfg.key) != 64 {
		t.Fatal("unsafe defaults")
	}
	t.Setenv("BC_BIND", "0.0.0.0")
	if _, e := settings(); e == nil {
		t.Fatal("unencrypted external listener")
	}
	t.Setenv("BC_SERVICE_TLS", "1")
	if _, e := settings(); e == nil {
		t.Fatal("missing TLS credentials")
	}
	t.Setenv("BC_ALLOW_REGISTRATION", "1")
	if _, e := settings(); e == nil || !strings.Contains(e.Error(), "closed registration") {
		t.Fatal("public registration")
	}
	t.Setenv("TEST_LOOPBACK", "1")
	t.Setenv("JWT_SECRET", strings.Repeat("y", 64))
	cfg, e = settings()
	check(e)
	if cfg.addr != "127.0.0.1:18080" {
		t.Fatal("test mode escaped loopback")
	}
}
