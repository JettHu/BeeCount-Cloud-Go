package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/ai"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/fx"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/ops"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type M = map[string]any
type server struct {
	*shared
	ctx context.Context
}
type shared struct {
	docs                     *ai.Docs
	draftImages              imageCache
	models                   *ai.Service
	archives                 ops.Managed
	backupWake               chan struct{}
	logs                     adminLogs
	imports                  importCache
	thumbnailMu              sync.Mutex
	exchange                 *fx.Service
	metrics                  counters
	restores                 restoreGate
	mux                      *http.ServeMux
	registrationClosed       bool
	factors, logins, invites attempts
	hashing                  chan struct{}
	socketAccess             *sql.Stmt
	db, reads                *sql.DB
	seenMu                   sync.Mutex
	seen                     map[deviceKey]string
	key                      []byte
	stmts                    sync.Map
	mu                       sync.Mutex
	clients                  map[*peer]struct{}
	stopping                 bool
	sockets                  sync.WaitGroup
	transfers                sync.Mutex
}
type session struct {
	ops               bool
	uid, device, sid  string
	webRead, webWrite bool
	expires           time.Time
}
type problem int
type apiError struct {
	status int
	detail string
}

func ensure(ok bool, status int, detail string) {
	if !ok {
		panic(apiError{status, detail})
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool, status int) {
	if !ok {
		panic(problem(status))
	}
}
func encoded(v any) string { b, e := json.Marshal(v); check(e); return string(b) }
func now() string          { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }
func id() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func open(dir, key string) *server {
	srv, err := newServer(dir, key)
	check(err)
	return srv
}
func newServer(dir, key string) (*server, error) {
	if len(key) < 48 {
		return nil, errors.New("short JWT key")
	}
	models, e := ai.New(os.Getenv("BC_AI_ENABLED") == "1", os.Getenv("BC_AI_BASE_URLS"))
	if e != nil {
		return nil, e
	}
	cfg, e := fx.Settings()
	if e != nil {
		return nil, e
	}
	ctx := context.Background()
	db, reads, e := store.Open(ctx, dir, os.Getenv("BC_READERS") != "0")
	if e != nil {
		return nil, e
	}
	if e = checkFactorKey(reads, []byte(key)); e != nil {
		db.Close()
		reads.Close()
		return nil, e
	}
	st, e := reads.Prepare(`SELECT coalesce((SELECT CASE WHEN ?1='' AND EXISTS(SELECT 1 FROM sync_changes WHERE change_id=?2 AND user_id=u.id AND scope='user') THEN 'live' WHEN EXISTS(SELECT 1 FROM ledger_members WHERE ledger_id=?1 AND user_id=u.id) THEN 'live'
 WHEN EXISTS(SELECT 1 FROM archived_members WHERE ledger_id=?1 AND user_id=u.id AND delete_cursor=?2 AND role='owner') THEN 'owner'
 WHEN EXISTS(SELECT 1 FROM archived_members WHERE ledger_id=?1 AND user_id=u.id AND delete_cursor=?2) THEN 'removed' END
 FROM users u JOIN devices d ON d.user_id=u.id WHERE u.id=?3 AND u.is_enabled=1 AND d.id=?4 AND d.revoked_at IS NULL AND ` + activeSession + `),'')`)
	if e != nil {
		db.Close()
		reads.Close()
		return nil, e
	}
	srv := &server{ctx: ctx, shared: &shared{restores: newRestoreGate(), mux: http.NewServeMux(), hashing: make(chan struct{}, 2), socketAccess: st, reads: reads, seen: make(map[deviceKey]string), db: db, key: []byte(key), clients: make(map[*peer]struct{})}}
	srv.models = models
	srv.docs, e = ai.NewDocs(dir, models)
	if e != nil {
		st.Close()
		db.Close()
		if reads != db {
			reads.Close()
		}
		models.Close()
		return nil, e
	}
	srv.exchange = fx.New(cfg, db, reads)
	srv.archives = ops.Managed{Data: dir, Dir: os.Getenv("BC_BACKUP_STORE"), Recipient: os.Getenv("BC_BACKUP_RECIPIENT"), Config: os.Getenv("BC_BACKUP_RCLONE_CONFIG"), Aliases: os.Getenv("BC_BACKUP_REMOTES")}
	srv.backupWake = make(chan struct{}, 1)
	srv.registerRoutes()
	return srv, nil
}
func Run() {
	cfg, err := settings()
	if err != nil {
		log.Fatal(err)
	}
	s, err := newServer(os.Getenv("DATA_DIR"), cfg.key)
	if err != nil {
		log.Fatal(err)
	}
	s.registrationClosed = os.Getenv("BC_ALLOW_REGISTRATION") != "1"
	h := http.Server{Addr: cfg.addr, TLSConfig: cfg.tls, Handler: s, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	s.serve(&h)
}
func (s *server) stmt(q string) *sql.Stmt {
	if v, ok := s.stmts.Load(q); ok {
		return v.(*sql.Stmt)
	}
	pool := s.db
	if strings.HasPrefix(q, "SELECT ") {
		pool = s.reads
	}
	st, e := pool.PrepareContext(s.ctx, q)
	check(e)
	v, old := s.stmts.LoadOrStore(q, st)
	if old {
		st.Close()
	}
	return v.(*sql.Stmt)
}
func (s *server) tx(f func(*store.Tx)) {
	check(store.Within(s.ctx, s.db, func(t *store.Tx) error { f(t); return nil }))
}
func exec(t *store.Tx, q string, args ...any) int64 {
	r, e := t.Exec(q, args...)
	check(e)
	n, e := r.LastInsertId()
	check(e)
	return n
}
