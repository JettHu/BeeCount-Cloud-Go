package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type blockedSocket struct {
	frames  chan M
	release chan struct{}
}

func (b *blockedSocket) SetWriteDeadline(time.Time) error { return nil }
func (b *blockedSocket) WriteJSON(x any) error            { b.frames <- x.(M); <-b.release; return nil }
func (b *blockedSocket) Close() error                     { close(b.release); return nil }
func fixture(t *testing.T) (*server, string) {
	s := open(t.TempDir(), strings.Repeat("x", 50))
	t.Cleanup(func() { check(s.Close()) })
	token := call(t, s, "", "/auth/register", M{"email": "local@example.org", "password": "test-only"}, 200)["access_token"].(string)
	call(t, s, token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	return s, token
}
func TestBlockedSocket(t *testing.T) {
	s, tok := fixture(t)
	u := s.verify(tok)
	var l ledger
	s.tx(func(tx *store.Tx) { l = lookup(tx, "family", u.uid) })
	b := &blockedSocket{make(chan M, 4), make(chan struct{})}
	p := newPeer(b, u)
	s.clients[p] = struct{}{}
	exited := make(chan struct{})
	go func() { defer close(exited); s.writeSocket(p) }()
	defer func() { p.close(); <-exited }()
	expect := func(n int64) {
		select {
		case f := <-b.frames:
			if f["serverCursor"] != n {
				t.Fatal(f)
			}
		case <-time.After(time.Second):
			t.Fatal("no frame")
		}
	}
	s.broadcast(l, 1)
	expect(1)
	finished := make(chan struct{})
	go func() {
		for n := int64(1000); n > 1; n-- {
			s.broadcast(l, n)
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("blocked broadcast")
	}
	b.release <- struct{}{}
	expect(1000)
	s.broadcast(l, 3)
	_, e := s.db.Exec("DELETE FROM ledger_members")
	check(e)
	s.broadcast(l, 1001)
	signal(p.pong)
	b.release <- struct{}{}
	select {
	case f := <-b.frames:
		if f["type"] != "pong" {
			t.Fatal(f)
		}
	case <-time.After(time.Second):
		t.Fatal("no pong")
	}
}
func TestStopConnections(t *testing.T) {
	s, tok := fixture(t)
	h := httptest.NewServer(s)
	defer h.Close()
	for i := range 20 {
		c, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.URL, "http")+"/ws?token="+tok, nil)
		check(e)
		defer c.Close()
		check(c.WriteMessage(1, []byte("ping")))
		_, _, e = c.ReadMessage()
		check(e)
		if i%2 == 0 {
			c.Close()
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); s.stopSockets() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("socket handlers leaked")
	}
	if len(s.peers(false)) != 0 {
		t.Fatal("stale peers")
	}
}

func TestBoundedPeerQueue(t *testing.T) {
	b := &blockedSocket{make(chan M), make(chan struct{})}
	p := newPeer(b, session{})
	defer p.close()
	for i := range maxPending {
		p.enqueue(ledger{id: string(rune('A' + i))}, 1)
	}
	p.enqueue(ledger{id: "A"}, 5)
	if p.pending["A"].cursor != 5 || len(p.pending) != maxPending {
		t.Fatal("unexpected queue state")
	}
	p.enqueue(ledger{id: "overflow"}, 6)
	select {
	case <-p.done:
	default:
		t.Fatal("unbounded connection")
	}
}

func TestQueuedAuthorization(t *testing.T) {
	s, tok := fixture(t)
	u := s.verify(tok)
	var family, other ledger
	call(t, s, tok, "/write/ledgers", M{"ledger_id": "other", "ledger_name": "Other", "currency": "CNY"}, 200)
	s.view(func(tx *store.Tx) { family = lookup(tx, "family", u.uid); other = lookup(tx, "other", u.uid) })
	b := &blockedSocket{make(chan M, 4), make(chan struct{})}
	p := newPeer(b, u)
	done := make(chan struct{})
	go func() { defer close(done); s.writeSocket(p) }()
	defer func() { p.close(); <-done }()
	recv := func(want string, n int64) {
		select {
		case f := <-b.frames:
			if f["ledgerId"] != want || f["serverCursor"] != n {
				t.Fatal(f)
			}
		case <-time.After(time.Second):
			t.Fatal("missing hint")
		}
	}
	p.enqueue(family, 10)
	recv("family", 10)
	p.enqueue(family, 9)
	p.enqueue(other, 11)
	b.release <- struct{}{}
	recv("other", 11)
	p.enqueue(family, 12)
	_, e := s.db.Exec("DELETE FROM ledger_members WHERE ledger_id=?", family.id)
	check(e)
	p.enqueue(other, 13)
	b.release <- struct{}{}
	recv("other", 13)
	// A further marker fences both possible map iteration orders.
	p.enqueue(other, 14)
	b.release <- struct{}{}
	recv("other", 14)
}
