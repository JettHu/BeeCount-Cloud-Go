package server

import (
	"database/sql"
	"encoding/base64"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

func (c *command) file() (M, []byte) {
	var key, ext, name, kind, hash string
	var n int
	var blob []byte
	check(c.reads.QueryRowContext(c.ctx, `SELECT f.id,l.external_id,f.file_name,f.mime_type,f.sha256,f.size_bytes,b.data FROM attachment_files f JOIN attachment_blobs b ON b.id=f.id JOIN ledgers l ON l.id=f.ledger_id JOIN ledger_members m ON m.ledger_id=l.id WHERE f.id=? AND m.user_id=? AND f.attachment_kind='transaction' AND f.size_bytes<=?`, c.str("file_id"), c.user.uid, maxAttachment).Scan(&key, &ext, &name, &kind, &hash, &n, &blob))
	require(len(blob) == n && digest(string(blob)) == hash, 409)
	return M{"file_id": key, "ledger_id": ext, "file_name": name, "mime_type": kind, "size_bytes": n, "sha256": hash, "resource_uri": "beecount://attachments/" + key}, blob
}
func (c *command) files() any {
	switch c.name {
	case "upload_attachment":
		blob, e := base64.StdEncoding.DecodeString(c.str("content_base64"))
		require(e == nil && len(blob) > 0 && len(blob) <= maxAttachment, 422)
		name := filepath.Base(c.str("file_name"))
		require(name != "" && name != "." && !strings.ContainsAny(name, "\r\n\\/"), 422)
		kind, _, e := mime.ParseMediaType(orString(c.str("mime_type"), http.DetectContentType(blob)))
		require(e == nil, 422)
		hash := digest(string(blob))
		return c.write(func(t *store.Tx, l ledger, _ map[ledger]int64) any {
			key := saveAttachment(t, l.id, c.user.uid, name, kind, hash, blob)
			return M{"file_id": key, "file_name": name, "mime_type": kind, "ledger_id": l.external, "size": len(blob), "size_bytes": len(blob), "sha256": hash}
		})
	case "list_attachments":
		var out M
		c.view(func(t *store.Tx) {
			l := c.book(t, false)
			out = gallery(t, store.Workspace{User: c.user.uid, Ledger: l.external}, url.Values{"q": {c.str("q")}, "limit": {strconv.Itoa(min(100, max(1, number(c.args["limit"], 40))))}, "offset": {strconv.Itoa(number(c.args["offset"], 0))}})
		})
		return out
	default:
		meta, blob := c.file()
		content := []mcp.Content{&mcp.TextContent{Text: encoded(meta)}}
		kind := textValue(meta["mime_type"])
		if len(blob) <= 8<<20 && (kind == "image/jpeg" || kind == "image/png" || kind == "image/webp" || kind == "image/gif") {
			content = append(content, &mcp.ImageContent{Data: blob, MIMEType: kind})
		} else if len(blob) <= 65536 && (strings.HasPrefix(kind, "text/") || kind == "application/json") && utf8.Valid(blob) {
			content = append(content, &mcp.TextContent{Text: strings.TrimPrefix(string(blob), "\ufeff")})
		} else {
			content = append(content, &mcp.ResourceLink{URI: textValue(meta["resource_uri"]), Name: textValue(meta["file_name"]), MIMEType: kind})
		}
		return &mcp.CallToolResult{Content: content}
	}
}

func linkSource(t *store.Tx, l ledger, key string, src M, plan string) M {
	system, external := textValue(src["source_system"]), textValue(src["source_id"])
	require(strings.TrimSpace(system) != "" && strings.TrimSpace(external) != "", 422)
	checkRevision(t, l, key, nil)
	var ref, prior, raw string
	e := t.QueryRow("SELECT id,sync_id,metadata FROM mcp_sources WHERE ledger_id=? AND system=? AND external_id=?", l.id, system, external).Scan(&ref, &prior, &raw)
	if e == sql.ErrNoRows {
		ref = id()
		raw = encoded(subset(src, "order_id file_sha256 row_number"))
		exec(t, "INSERT INTO mcp_sources VALUES(?,?,?,?,?,?,nullif(?,''))", ref, l.id, key, system, external, raw, plan)
	} else {
		check(e)
		require(prior == key, 409)
	}
	return M{"id": ref, "sync_id": key, "source_system": system, "source_id": external, "metadata": objectJSON(raw)}
}
func (c *command) sources() any {
	if c.name == "list_transaction_sources" {
		out := []M{}
		c.view(func(t *store.Tx) {
			l := c.book(t, false)
			key := c.str("sync_id")
			rows, e := t.Query("SELECT id,system,external_id,metadata FROM mcp_sources WHERE ledger_id=? AND sync_id=? ORDER BY rowid", l.id, key)
			check(e)
			defer rows.Close()
			for rows.Next() {
				var ref, system, external, raw string
				check(rows.Scan(&ref, &system, &external, &raw))
				out = append(out, M{"id": ref, "sync_id": key, "source_system": system, "source_id": external, "metadata": objectJSON(raw)})
			}
			check(rows.Err())
		})
		return out
	}
	return c.write(func(t *store.Tx, l ledger, _ map[ledger]int64) any {
		if c.name == "link_transaction_source" {
			return linkSource(t, l, c.str("sync_id"), c.args["source"].(M), "")
		}
		if !c.confirmed() {
			return confirmation()
		}
		res, e := t.Exec("DELETE FROM mcp_sources WHERE ledger_id=? AND id=?", l.id, c.str("reference_id"))
		check(e)
		n, e := res.RowsAffected()
		check(e)
		require(n == 1, 404)
		return M{"status": "unlinked"}
	})
}
