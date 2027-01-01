package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const maxPending = 64

type notification struct {
	ledger ledger
	cursor int64
}
type socketWriter interface {
	SetWriteDeadline(time.Time) error
	WriteJSON(any) error
	Close() error
}
type peer struct {
	user    session
	conn    socketWriter
	mu      sync.Mutex
	pending map[string]notification
	wake    chan struct{}
	pong    chan struct{}
	roles   chan roleChange
	done    chan struct{}
	stop    sync.Once
}

func newPeer(c socketWriter, u session) *peer {
	return &peer{roles: make(chan roleChange, maxPending), user: u, conn: c, pending: make(map[string]notification), wake: make(chan struct{}, 1), pong: make(chan struct{}, 1), done: make(chan struct{})}
}
func (p *peer) close() { p.stop.Do(func() { close(p.done); p.conn.Close() }) }
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (p *peer) enqueue(l ledger, n int64) {
	p.mu.Lock()
	prev, exists := p.pending[l.id]
	if !exists && len(p.pending) >= maxPending {
		p.mu.Unlock()
		p.close()
		return
	}
	if n > prev.cursor {
		p.pending[l.id] = notification{l, n}
	}
	p.mu.Unlock()
	signal(p.wake)
}
func (s *server) socket(w http.ResponseWriter, r *http.Request, u session) {
	up := websocket.Upgrader{}
	c, e := up.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	p := newPeer(c, u)
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		p.close()
		return
	}
	s.clients[p] = struct{}{}
	s.sockets.Add(1)
	s.mu.Unlock()
	exited := make(chan struct{})
	go func() { defer close(exited); s.writeSocket(p) }()
	defer func() {
		s.mu.Lock()
		delete(s.clients, p)
		s.mu.Unlock()
		p.close()
		<-exited
		s.sockets.Done()
	}()
	c.SetReadLimit(1024)
	c.SetReadDeadline(u.expires)
	for {
		_, b, e := c.ReadMessage()
		if e != nil {
			return
		}
		if string(b) == "ping" {
			signal(p.pong)
		}
	}
}
func (s *server) peers(stop bool) []*peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stop {
		s.stopping = true
	}
	list := make([]*peer, 0, len(s.clients))
	for p := range s.clients {
		list = append(list, p)
	}
	return list
}
func (s *server) stopSockets() {
	for _, p := range s.peers(true) {
		p.close()
	}
	s.sockets.Wait()
}
func (s *server) broadcast(l ledger, cur int64) {
	for _, p := range s.peers(false) {
		p.enqueue(l, cur)
	}
}
func (p *peer) send(payload M) bool {
	return p.conn.SetWriteDeadline(time.Now().Add(time.Second)) == nil && p.conn.WriteJSON(payload) == nil
}

// Only this goroutine writes frames. A cursor is a wakeup hint; /sync/pull
// remains authoritative. Recheck authorization after dequeue, not at enqueue.
func (s *server) writeSocket(p *peer) {
	defer p.close()
	last := make(map[string]int64)
	for {
		select {
		case <-p.done:
			return
		case change := <-p.roles:
			allowed, err := s.socketAccessFor(p, change.ledger, 0)
			if err != nil {
				return
			}
			if allowed == "" {
				continue
			}
			for _, event := range change.events() {
				if !p.send(event) {
					return
				}
			}
		case <-p.pong:
			if !p.send(M{"type": "pong"}) {
				return
			}
		case <-p.wake:
			p.mu.Lock()
			batch := p.pending
			p.pending = make(map[string]notification)
			p.mu.Unlock()
			// A newer cursor on a different ledger must not suppress a pending hint.
			for _, item := range batch {
				select {
				case <-p.done:
					return
				default:
				}
				if item.cursor <= last[item.ledger.id] {
					continue
				}
				allowed, err := s.socketAccessFor(p, item.ledger, item.cursor)
				if err != nil {
					return
				}
				if allowed == "" {
					continue
				}
				if _, ok := last[item.ledger.id]; !ok && len(last) >= maxPending {
					return
				}
				last[item.ledger.id] = item.cursor
				if allowed == "removed" {
					if !p.send(M{"type": "member_change", "ledgerId": item.ledger.external, "changeType": "removed", "userId": p.user.uid, "reason": "ledger_deleted"}) {
						return
					}
					continue
				}
				if !p.send(M{"type": "sync_change", "ledgerId": item.ledger.external, "serverCursor": item.cursor, "serverTimestamp": now()}) {
					return
				}
			}
		}
	}
}

func (s *server) disconnect(uid, device, sid string) {
	for _, p := range s.peers(false) {
		u := p.user
		if u.uid == uid && u.device == device && (sid == "" || sid == u.sid) {
			p.close()
		}
	}
}

func (s *server) socketAccessFor(p *peer, l ledger, cursor int64) (string, error) {
	u := p.user
	var allowed string
	err := s.socketAccess.QueryRowContext(s.ctx, l.id, cursor, u.uid, u.device, u.sid).Scan(&allowed)
	if !time.Now().Before(u.expires) {
		return "", context.DeadlineExceeded
	}
	return allowed, err
}
