package server

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type runtimeConfig struct {
	addr, key string
	tls       *tls.Config
}

// The test launcher always stays on loopback. Service credentials are supplied
// by systemd, not baked into the binary or printed in process arguments.
func settings() (runtimeConfig, error) {
	var cfg runtimeConfig
	host := "127.0.0.1"
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil || port < 1 || port > 65535 {
		return cfg, errors.New("invalid PORT")
	}
	cert, key := os.Getenv("BC_TLS_CERT"), os.Getenv("BC_TLS_KEY")
	if os.Getenv("TEST_LOOPBACK") == "1" {
		cfg.key = os.Getenv("JWT_SECRET")
	} else {
		dir := os.Getenv("CREDENTIALS_DIRECTORY")
		if !filepath.IsAbs(dir) {
			return cfg, errors.New("service credentials missing")
		}
		raw, e := os.ReadFile(filepath.Join(dir, "jwt"))
		if e != nil {
			return cfg, e
		}
		cfg.key = strings.TrimSpace(string(raw))
		if h := os.Getenv("BC_BIND"); h != "" {
			host = h
		}
		if net.ParseIP(host) == nil {
			return cfg, errors.New("BC_BIND must be a literal IP")
		}
		if os.Getenv("BC_SERVICE_TLS") == "1" {
			cert, key = filepath.Join(dir, "cert"), filepath.Join(dir, "key")
		}
		if !net.ParseIP(host).IsLoopback() && (cert == "" || key == "" || os.Getenv("BC_ALLOW_REGISTRATION") == "1") {
			return cfg, errors.New("external listener requires TLS and closed registration")
		}
	}
	if len(cfg.key) < 48 {
		return cfg, errors.New("short JWT key")
	}
	if cert != "" || key != "" {
		pair, e := tls.LoadX509KeyPair(cert, key)
		if e != nil {
			return cfg, e
		}
		cfg.tls = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	}
	cfg.addr = net.JoinHostPort(host, strconv.Itoa(port))
	return cfg, nil
}

// systemd Type=notify. Only advertise readiness after opening the database,
// validating the credentials and binding the actual socket.
func notifyReady() error {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return nil
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = fmt.Fprint(conn, "READY=1")
	return err
}
