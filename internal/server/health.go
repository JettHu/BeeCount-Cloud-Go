package server

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"log"
	"sync/atomic"
	"time"
)

// Keep the public Prometheus surface bounded and free of user-supplied labels.
type counters struct {
	requests, errors, push, pull, pushFailed, pullFailed atomic.Uint64
	status                                               [6]atomic.Uint64
}

func (s *server) registerHealth() {
	s.bind("GET /healthz", true, func(q *request) (any, error) { return M{"status": "ok"}, nil })
	s.bind("GET /ready", true, func(q *request) (any, error) {
		ctx, cancel := context.WithTimeout(q.ctx, time.Second)
		defer cancel()
		var one int
		if q.db.QueryRowContext(ctx, "SELECT 1").Scan(&one) != nil {
			return nil, problem(503)
		}
		return M{"status": "ready"}, nil
	})
	s.bind("GET /metrics", true, func(q *request) (any, error) {
		q.w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		emit := func(name string, n uint64) {
			fmt.Fprintf(q.w, "# TYPE beecount_%s counter\nbeecount_%s %d\n", name, name, n)
		}
		c := &q.metrics
		emit("http_requests_total", c.requests.Load())
		emit("http_errors_total", c.errors.Load())
		for i := 2; i <= 5; i++ {
			emit(fmt.Sprintf("http_status_%dxx_total", i), c.status[i].Load())
		}
		emit("sync_push_requests_total", c.push.Load())
		emit("sync_pull_requests_total", c.pull.Load())
		emit("sync_push_failed_total", c.pushFailed.Load())
		emit("sync_pull_failed_total", c.pullFailed.Load())
		return nil, nil
	})
	s.api("GET devices/{device_id}/sync-health", func(q *request) (any, error) {
		if !q.u.webRead {
			return nil, problem(403)
		}
		var h store.DeviceHealth
		err := store.Within(q.ctx, q.reads, func(t *store.Tx) error {
			var e error
			h, e = t.Health(q.u.uid, q.param("device_id"))
			return e
		})
		if err == sql.ErrNoRows {
			return nil, apiError{404, "Device not found"}
		}
		return h, err
	})
}

// Record internal errors after rollback, never overwriting the original response.
func (q *request) observe(status int) {
	if q.r.URL.Path == "/ws" {
		return
	}
	q.logs.add(q.r.Pattern, status)
	c := &q.metrics
	c.status[status/100].Add(1)
	if status >= 500 {
		c.errors.Add(1)
	}
	if q.u.uid == "" {
		return
	}
	var device, direction string
	switch q.r.Pattern {
	case "POST /api/v1/sync/push":
		c.push.Add(1)
		if status >= 400 {
			c.pushFailed.Add(1)
		}
		device, direction = q.b.Device, "push"
	case "GET /api/v1/sync/pull":
		c.pull.Add(1)
		if status >= 400 {
			c.pullFailed.Add(1)
		}
		params := q.r.URL.Query()
		device, direction = params.Get("device_id"), "pull"
		if device == "" {
			device = params.Get("restore_device_id")
		}
	}
	if status < 500 || device == "" {
		return
	}
	ctx, cancel := context.WithTimeout(q.ctx, time.Second)
	defer cancel()
	if e := store.Within(ctx, q.db, func(t *store.Tx) error { return t.FailSync(q.u.uid, device, direction, "server_error", id(), now()) }); e != nil {
		log.Printf("sync health unavailable: %T", e)
	}
}
