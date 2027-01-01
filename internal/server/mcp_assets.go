package server

import (
	"context"
	"errors"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/ai"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (s *server) registerResources(srv *mcp.Server) {
	for kind, param := range map[string]string{"attachments": "file_id", "exports": "export_id"} {
		prefix := "beecount://" + kind + "/"
		srv.AddResourceTemplate(&mcp.ResourceTemplate{Name: kind, URITemplate: prefix + "{" + param + "}"}, func(ctx context.Context, req *mcp.ReadResourceRequest) (res *mcp.ReadResourceResult, err error) {
			p, ok := ctx.Value(principalKey{}).(principal)
			if !ok || !p.read {
				return nil, errors.New("not authorized")
			}
			start := time.Now()
			defer func() {
				if recover() != nil {
					res = nil
					err = errors.New("resource unavailable")
				}
				status := "ok"
				if err != nil {
					status = "error"
				}
				s.recordCall(p, "read_"+strings.TrimSuffix(kind, "s")+"_resource", status, time.Since(start))
			}()
			uri := req.Params.URI
			key, ok := strings.CutPrefix(uri, prefix)
			require(ok && uuidPattern.MatchString(key), 404)
			c := command{server: &server{shared: s.shared, ctx: ctx}, user: session{uid: p.uid}, args: M{param: key}}
			content := &mcp.ResourceContents{URI: uri}
			if kind == "exports" {
				c.view(func(t *store.Tx) {
					r, _ := c.load(t, key, "export", false)
					content.Text = textValue(r.Data["csv"])
					content.MIMEType = "text/csv"
				})
			} else {
				_, content.Blob = c.file()
				content.MIMEType = "application/octet-stream"
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{content}}, nil
		})
	}
}
func (c *command) parseAI() any {
	require(c.models != nil, 503)
	in := ai.Input{Text: c.str("text"), Locale: orString(c.str("locale"), "zh"), Ledger: c.str("ledger_id")}
	route := "parse-tx-text"
	if c.name == "parse_receipt" {
		meta, data := c.file()
		in.Image = data
		in.Ledger = textValue(meta["ledger_id"])
		in.MIME = textValue(meta["mime_type"])
		require(len(data) <= maxDraftImage && slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, in.MIME) && http.DetectContentType(data) == in.MIME, 422)
		route = "parse-tx-image"
	} else {
		require(strings.TrimSpace(in.Text) != "" && len([]rune(in.Text)) <= 5000, 422)
		c.view(func(t *store.Tx) { in.Ledger = c.book(t, true).external })
	}
	require(c.models.Begin(c.user.uid, route), 429)
	defer c.models.End()
	q := request{server: c.server, u: c.user}
	parsed, e := q.parseDrafts(in)
	check(e)
	out := parsed.(M)
	if c.name != "parse_and_create_from_text" {
		out["writes_performed"] = false
		if in.Image != nil {
			out["file_id"] = c.str("file_id")
			out["ledger_id"] = in.Ledger
			out["attachments"] = []string{c.str("file_id")}
		}
		return out
	}
	var drafts []M
	decode(out["tx_drafts"], &drafts)
	if len(drafts) == 0 {
		return M{"status": "parse_failed", "parsed": out}
	}
	d := drafts[0]
	var b createArgs
	decode(subset(d, "amount currency happened_at note tags"), &b)
	b.Ledger = in.Ledger
	b.Kind = textValue(d["type"])
	b.Category = textValue(d["category_name"])
	b.Account = textValue(d["account_name"])
	b.From = textValue(d["from_account_name"])
	b.To = textValue(d["to_account_name"])
	b.Note = orString(b.Note, in.Text)
	result, e := createTool(c.server, c.user, b)
	check(e)
	return M{"status": "created", "parsed": d, "transaction": result}
}
