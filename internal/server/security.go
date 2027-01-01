package server

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
	"sync"
	"time"
)

// Bound both concurrent password work and distinct keys per minute.
// Do not rely on client-supplied forwarding headers on loopback.
type attempts struct {
	mu     sync.Mutex
	until  time.Time
	counts map[string]int
}

func (a *attempts) allow(key string, clock time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !clock.Before(a.until) {
		a.counts = map[string]int{}
		a.until = clock.Add(time.Minute)
	}
	if a.counts[key] >= 10 || a.counts[""] >= 60 {
		return false
	}
	a.counts[key]++
	a.counts[""]++
	return true
}
func hash(pass string, salt []byte) string {
	key, e := pbkdf2.Key(sha256.New, pass, salt, 600000, 32)
	check(e)
	return "pbkdf2$600000$" + base64.StdEncoding.EncodeToString(salt) + "$" + base64.StdEncoding.EncodeToString(key)
}
func matches(pass, h string) bool {
	parts := strings.Split(h, "$")
	iterations := 600000
	encoding := base64.StdEncoding
	switch {
	case len(parts) == 4 && parts[0] == "pbkdf2" && parts[1] == "600000":
	case len(parts) == 5 && parts[0] == "" && parts[1] == "pbkdf2-sha256" && parts[2] == "29000":
		iterations = 29000
		encoding = base64.RawStdEncoding
		parts = strings.Split(strings.ReplaceAll(h, ".", "+"), "$")[1:]
	default:
		return false
	}
	salt, e := encoding.DecodeString(parts[2])
	if e != nil || len(salt) != 16 {
		return false
	}
	expected, e := encoding.DecodeString(parts[3])
	if e != nil || len(expected) != 32 {
		return false
	}
	got, e := pbkdf2.Key(sha256.New, pass, salt, iterations, 32)
	return e == nil && subtle.ConstantTimeCompare(got, expected) == 1
}
