package ai

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

type Source struct {
	Path    string `json:"doc_path"`
	Title   string `json:"doc_title"`
	Section string `json:"section"`
	URL     string `json:"url"`
}
type chunk struct {
	Source
	Content string `json:"content"`
	id      int64
	vector  []float32
}
type language struct {
	Built *string `json:"build_time"`
	Count int     `json:"chunk_count"`
	Dim   int     `json:"dim"`
}
type index struct {
	language
	chunks  []chunk
	lexical bool
}

const maxIndex = 64 << 20

var invalidIndex = errors.New("invalid document index")

// Only read actual tables, never views, attached databases or extension
// code. Copy validated data into an immutable generation before publication.
func loadIndex(ctx context.Context, file, model string) (*index, error) {
	st, e := os.Lstat(file)
	if e != nil || !st.Mode().IsRegular() || st.Size() > maxIndex {
		return nil, invalidIndex
	}
	path, e := filepath.Abs(file)
	if e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: path}).String()+"?mode=ro&immutable=1&_query_only=1")
	if e != nil {
		return nil, e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.ExecContext(ctx, "PRAGMA trusted_schema=OFF"); e != nil {
		return nil, e
	}
	var tables int
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN ('meta','chunks') AND upper(sql) LIKE 'CREATE TABLE%'").Scan(&tables); e != nil || tables != 2 {
		return nil, invalidIndex
	}
	var name, dim string
	idx := new(index)
	if e = db.QueryRowContext(ctx, `SELECT (SELECT value FROM meta WHERE key='embedding_model'),(SELECT value FROM meta WHERE key='dim'),(SELECT value FROM meta WHERE key='build_time'),EXISTS(SELECT 1 FROM sqlite_schema WHERE name='chunks_fts' AND type='table')`).Scan(&name, &dim, &idx.Built, &idx.lexical); e != nil || name != model {
		return nil, invalidIndex
	}
	idx.Dim, e = strconv.Atoi(dim)
	if e != nil || idx.Dim < 1 || idx.Dim > 8192 {
		return nil, invalidIndex
	}
	rows, e := db.QueryContext(ctx, "SELECT id,content,doc_path,doc_title,coalesce(section,''),url,vector FROM chunks ORDER BY id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		var c chunk
		var raw []byte
		if e = rows.Scan(&c.id, &c.Content, &c.Path, &c.Title, &c.Section, &c.URL, &raw); e != nil {
			return nil, e
		}
		size += len(c.Content) + len(c.Path) + len(c.Title) + len(c.Section) + len(c.URL) + len(raw)
		if size > maxIndex || len(idx.chunks) >= 50000 || len(c.Content) > 65536 || len(c.Path)+len(c.Title)+len(c.Section)+len(c.URL) > 8192 || len(raw) != idx.Dim*4 {
			return nil, invalidIndex
		}
		if len(idx.chunks) > 0 && c.id <= idx.chunks[len(idx.chunks)-1].id {
			return nil, invalidIndex
		}
		u, e := url.Parse(c.URL)
		if e != nil || u.User != nil || !(u.Scheme == "https" && u.Hostname() != "" || strings.HasPrefix(c.URL, "/") && !strings.HasPrefix(c.URL, "//") && !strings.Contains(c.URL, "\\")) {
			return nil, invalidIndex
		}
		c.vector = make([]float32, idx.Dim)
		var norm float64
		for i := range c.vector {
			v := math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
			norm += float64(v) * float64(v)
			c.vector[i] = v
		}
		if math.IsNaN(norm) || math.IsInf(norm, 0) {
			return nil, invalidIndex
		}
		if norm > 0 {
			scale := math.Sqrt(norm)
			for i, v := range c.vector {
				c.vector[i] = float32(float64(v) / scale)
			}
		}
		idx.chunks = append(idx.chunks, c)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	idx.Count = len(idx.chunks)
	if idx.Count == 0 {
		return nil, invalidIndex
	}
	return idx, nil
}
