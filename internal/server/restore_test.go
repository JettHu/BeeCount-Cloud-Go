package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSpill(t *testing.T) {
	var b snapshotBuffer
	defer b.close()
	a := bytes.Repeat([]byte("a"), spillThreshold)
	if _, e := b.Write(a); e != nil || b.file != nil {
		t.Fatal(e)
	}
	if _, e := b.Write([]byte("b")); e != nil || b.file == nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(b.file.Name()); !os.IsNotExist(e) {
		t.Fatal("temporary file still linked", e)
	}
	r, e := b.reader()
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(r)
	if e != nil || !bytes.Equal(got, append(a, 'b')) {
		t.Fatal("spill corrupted", e)
	}
}
func TestRestoreGate(t *testing.T) {
	g := newRestoreGate()
	if e := g.acquire(t.Context()); e != nil {
		t.Fatal(e)
	}
	defer g.release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 3)
	for range 3 {
		go func() { done <- g.acquire(ctx) }()
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(g.admitted) < 4 {
		if time.Now().After(deadline) {
			t.Fatal("missing waiter")
		}
		time.Sleep(time.Millisecond)
	}
	if g.acquire(t.Context()) != problem(503) {
		t.Fatal("queue is unbounded")
	}
	cancel()
	for range 3 {
		if e := <-done; !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	}
	if len(g.admitted) != 1 {
		t.Fatal("leaked slot")
	}
}

type stalledResponse struct {
	*httptest.ResponseRecorder
	entered, release chan struct{}
}

func (w stalledResponse) Write(b []byte) (int, error) {
	select {
	case <-w.entered:
	default:
		close(w.entered)
	}
	<-w.release
	return w.ResponseRecorder.Write(b)
}
func TestSlowFullReleasesReader(t *testing.T) {
	t.Setenv("BC_READERS", "0")
	s := open(t.TempDir(), strings.Repeat("s", 50))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "test@example.org", "password": "temporary"}, 200)
	token := a["access_token"].(string)
	call(t, s, token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Test", "currency": "CNY"}, 200)
	const note = "记录\n\"🌻\\\t末尾"
	call(t, s, token, writePath, purchase(note), 200)
	out := call(t, s, token, fullPath, nil, 200)
	content := out["snapshot"].(M)["payload"].(M)["content"].(string)
	var snapshot struct{ Items []M }
	if e := json.Unmarshal([]byte(content), &snapshot); e != nil || len(snapshot.Items) != 1 || snapshot.Items[0]["note"] != note {
		t.Fatal("snapshot escaping", e, content)
	}
	req := httptest.NewRequest("GET", "/api/v1"+fullPath, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := stalledResponse{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	done := make(chan struct{})
	go func() { defer close(done); s.ServeHTTP(w, req) }()
	defer func() { close(w.release); <-done }()
	select {
	case <-w.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no response")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if e := s.db.PingContext(ctx); e != nil {
		t.Fatal("blocked on network client", e)
	}
}

func FuzzSnapshotFragment(f *testing.F) {
	for _, s := range []string{"", "abc", "引号\"\n\\\t\x00\u2028<>🌻", strings.Repeat("\\", 4096), "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		raw, e := json.Marshal(M{"note": s})
		check(e)
		want, e := json.Marshal(string(raw))
		check(e)
		var buf bytes.Buffer
		w := bufio.NewWriterSize(&buf, 32)
		check(writeFragment(w, raw))
		check(w.Flush())
		if !bytes.Equal(buf.Bytes(), want[1:len(want)-1]) {
			t.Fatal("fragment escaping differs")
		}
	})
}
