package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type principalKey struct{}
type bookArgs struct {
	Ledger string `json:"ledger_id"`
}

func (s *server) registerMCP() {
	// Compile each tool set once on first authorized use, then choose a restricted tool set on every HTTP request.
	servers := map[int]func() *mcp.Server{}
	for _, mask := range []int{1, 2, 3} {
		servers[mask] = sync.OnceValue(func() *mcp.Server {
			srv := mcp.NewServer(&mcp.Implementation{Name: "beecount-go", Version: "1"}, nil)
			registerMore(s, srv, mask)
			if mask&1 != 0 {
				registerReportTools(s, srv)
				registerCatalog(s, srv)
				registerReads(s, srv)
				tool(s, srv, "list_transactions", "Filter and page ledger transactions. Use the same filters with next_cursor. Dates are inclusive local days.", listTransactionsTool)

			}
			if mask&2 != 0 {
				tool(s, srv, "create_transaction", "Create income, expense or a complete transfer. Use stable IDs and reuse idempotency_key only for retries. Specify ledger_id when several exist.", createTool)
			}
			return srv
		})
	}
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		p := r.Context().Value(principalKey{}).(principal)
		mask := 0
		if p.read {
			mask |= 1
		}
		if p.write {
			mask |= 2
		}
		if mask == 0 {
			return nil
		}
		return servers[mask]()
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	s.mux.HandleFunc("/api/v1/mcp", func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Origin")) > 0 {
			http.Error(w, "browser origins not allowed", 403)
			return
		}
		p, e := s.identify(r)
		if e != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="beecount"`)
			s.writeError(w, e)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
		w.Header().Set("Cache-Control", "no-store")
		transport.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

func tool[I any](s *server, srv *mcp.Server, name, description string, fn func(*server, session, I) (any, error)) {
	spec := &mcp.Tool{Name: name, Description: description}
	if schema, ok := moreSchemas[name]; ok {
		spec.InputSchema = schema
	}
	mcp.AddTool(srv, spec, func(ctx context.Context, _ *mcp.CallToolRequest, arg I) (res *mcp.CallToolResult, out any, err error) {
		p, ok := ctx.Value(principalKey{}).(principal)
		if !ok {
			return nil, nil, errors.New("not authorized")
		}
		start := time.Now()
		defer func() {
			if recover() != nil {
				err = errors.New("tool failed")
			}
			status := "ok"
			if err != nil {
				status = "error"
				err = errors.New("request refused or invalid; check ledger membership and arguments")
			}
			s.recordCall(p, name, status, time.Since(start))
		}()
		a := &server{shared: s.shared, ctx: ctx}
		result, e := fn(a, session{uid: p.uid, device: "pat:" + p.key}, arg)
		if e != nil {
			return nil, nil, e
		}
		if custom, ok := result.(*mcp.CallToolResult); ok {
			return custom, nil, nil
		}
		// FastMCP emits one text block per list item plus a structured envelope.
		if items, ok := result.([]M); ok && name != "list_members" {
			blocks := make([]mcp.Content, 0, len(items))
			for _, item := range items {
				blocks = append(blocks, &mcp.TextContent{Text: encoded(item)})
			}
			return &mcp.CallToolResult{Content: blocks, StructuredContent: M{"result": items}}, nil, nil
		}
		data, e := json.Marshal(result)
		if e != nil {
			return nil, nil, e
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}, StructuredContent: result}, nil, nil
	})
}
func (s *server) recordCall(p principal, name, status string, d time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	e := store.Within(ctx, s.db, func(t *store.Tx) error {
		stamp := now()
		if _, e := t.Exec("UPDATE access_keys SET last_used=? WHERE id=?", stamp, p.key); e != nil {
			return e
		}
		if _, e := t.Exec("INSERT INTO tool_calls(user_id,key_id,prefix,label,tool,status,elapsed_ms,called_at) VALUES(?,?,?,?,?,?,?,?)", p.uid, p.key, p.prefix, p.label, name, status, d.Milliseconds(), stamp); e != nil {
			return e
		}
		_, e := t.Exec("DELETE FROM tool_calls WHERE user_id=?1 AND id<=(SELECT id FROM tool_calls WHERE user_id=?1 ORDER BY id DESC LIMIT 1 OFFSET 1000)", p.uid)
		return e
	})
	if e != nil {
		log.Printf("tool audit: %T", e)
	}
}
