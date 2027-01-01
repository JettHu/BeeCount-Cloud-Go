package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

// A single full restore is built and delivered at a time. Regular pull and
// writes do not acquire this gate. Bound both waiting requests and wait time.
type restoreGate struct{ active, admitted chan struct{} }

func newRestoreGate() restoreGate { return restoreGate{make(chan struct{}, 1), make(chan struct{}, 4)} }
func (g restoreGate) acquire(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	select {
	case g.admitted <- struct{}{}:
	default:
		return problem(503)
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case g.active <- struct{}{}:
		return nil
	case <-ctx.Done():
		<-g.admitted
		return ctx.Err()
	case <-timer.C:
		<-g.admitted
		return problem(503)
	}
}
func (g restoreGate) release() { <-g.active; <-g.admitted }

// Avoid holding a SQLite reader during network I/O. Spill only large results,
// unlink before the first write, and close the descriptor on every exit.
const spillThreshold = 256 << 10

type snapshotBuffer struct {
	mem  bytes.Buffer
	file *os.File
	size int64
}

func (b *snapshotBuffer) Write(p []byte) (int, error) {
	if b.file == nil && b.mem.Len()+len(p) > spillThreshold {
		f, e := os.CreateTemp("", "beecount-full-*")
		if e != nil {
			return 0, e
		}
		b.file = f
		if e = os.Remove(f.Name()); e != nil {
			return 0, e
		}
		if _, e = b.mem.WriteTo(f); e != nil {
			return 0, e
		}
		b.mem = bytes.Buffer{}
	}
	var dst io.Writer = &b.mem
	if b.file != nil {
		dst = b.file
	}
	n, e := dst.Write(p)
	b.size += int64(n)
	return n, e
}
func (b *snapshotBuffer) close() {
	if b.file != nil {
		b.file.Close()
	}
}
func (b *snapshotBuffer) reader() (io.Reader, error) {
	if b.file == nil {
		return &b.mem, nil
	}
	_, e := b.file.Seek(0, io.SeekStart)
	return b.file, e
}

// The protocol embeds the snapshot as a JSON string. Escape complete row
// fragments separately so neither the inner nor outer document is materialized.
func writeFragment(w *bufio.Writer, raw []byte) error {
	// Only accepts json.Marshal output. It has already escaped control
	// characters, HTML-sensitive bytes and U+2028/U+2029. Only quotes and
	// backslashes need escaping at the outer string boundary.
	start := 0
	for i, b := range raw {
		if b != '"' && b != '\\' {
			continue
		}
		if _, err := w.Write(raw[start:i]); err != nil {
			return err
		}
		if err := w.WriteByte('\\'); err != nil {
			return err
		}
		start = i
	}
	_, err := w.Write(raw[start:])
	return err
}
func writeSnapshot(w *bufio.Writer, t *store.Tx, l ledger, cur, latest int64) error {
	meta := snapshotMetadata(t, l)
	id, e := json.Marshal(l.external)
	if e != nil {
		return e
	}
	head, e := json.Marshal(M{"ledger_id": l.external, "change_id": cur, "entity_type": "ledger_snapshot", "entity_sync_id": l.external, "action": "upsert", "scope": "ledger", "updated_at": now(), "updated_by_device_id": nil})
	if e != nil {
		return e
	}
	// The outer snapshot object is always non-empty. Append payload last.
	w.WriteString(`{"ledger_id":`)
	w.Write(id)
	w.WriteString(`,"latest_cursor":`)
	w.WriteString(strconv.FormatInt(latest, 10))
	w.WriteString(`,"snapshot":`)
	w.Write(head[:len(head)-1])
	w.WriteString(`,"payload":{"metadata":{"source":"lazy_rebuild"},"content":"{\"items\":[`)
	count := 0
	e = t.WalkSnapshot(l.id, func(row []byte) error {
		if count > 0 {
			w.WriteByte(',')
		}
		count++
		return writeFragment(w, row)
	})
	if e != nil {
		return e
	}
	meta["count"] = count
	tail, e := json.Marshal(meta)
	if e != nil {
		return e
	}
	w.WriteString("],")
	if e = writeFragment(w, tail[1:]); e != nil {
		return e
	}
	_, e = w.WriteString("\"}}}\n")
	return e
}
func (q *request) full(ext string) error {
	if e := q.restores.acquire(q.ctx); e != nil {
		if e == problem(503) {
			q.w.Header().Set("Retry-After", "3")
		}
		return e
	}
	defer q.restores.release()
	var data snapshotBuffer
	defer data.close()
	w := bufio.NewWriterSize(&data, 32<<10)
	e := store.Within(q.ctx, q.reads, func(t *store.Tx) error {
		latest, e := t.AccessibleCursor(q.u.uid)
		if e != nil {
			return e
		}
		l, found := findLedger(t, ext, q.u.uid)
		if found {
			var cur int64
			if e = t.QueryRow("SELECT coalesce(max(change_id),0) FROM sync_changes WHERE ledger_id=?", l.id).Scan(&cur); e != nil {
				return e
			}
			if cur != 0 {
				return writeSnapshot(w, t, l, cur, latest)
			}
		}
		return json.NewEncoder(w).Encode(M{"ledger_id": ext, "snapshot": nil, "latest_cursor": latest})
	})
	if e != nil {
		return e
	}
	if e = w.Flush(); e != nil {
		return e
	}
	src, e := data.reader()
	if e != nil {
		return e
	}
	if e = q.ctx.Err(); e != nil {
		return e
	}
	rc := http.NewResponseController(q.w)
	if rc.SetWriteDeadline(time.Now().Add(2*time.Minute)) == nil {
		defer rc.SetWriteDeadline(time.Time{})
	}
	q.w.Header().Set("Content-Type", "application/json")
	q.w.Header().Set("Content-Length", strconv.FormatInt(data.size, 10))
	if _, e = io.CopyN(q.w, src, data.size); e != nil {
		log.Printf("snapshot delivery: %T", e)
	}
	return nil
}
