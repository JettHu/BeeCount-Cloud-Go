package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Status struct {
	Source    string              `json:"source"`
	Hash      *string             `json:"corpus_hash"`
	Model     *string             `json:"embedding_model"`
	Languages map[string]language `json:"languages"`
	Checked   *time.Time          `json:"last_checked_at"`
	Updated   *time.Time          `json:"last_updated_at"`
	Error     *string             `json:"last_error"`
	Remote    *string             `json:"remote_corpus_hash"`
	Latest    *bool               `json:"is_latest"`
}
type Docs struct {
	root, base, model string
	embed             Provider
	upstream          *Service
	mu                sync.RWMutex
	status            Status
	active            map[string]*index
	refresh           sync.Mutex
}

func blank(source string) Status {
	return Status{Source: source, Languages: map[string]language{"zh": {}, "en": {}}}
}
func NewDocs(data string, models *Service) (*Docs, error) {
	if os.Getenv("BC_RAG_ENABLED") != "1" {
		return nil, nil
	}
	if models == nil {
		return nil, errors.New("BC_RAG_ENABLED requires BC_AI_ENABLED")
	}
	base := clean(os.Getenv("RAG_INDEX_SOURCE_URL"))
	embedding := clean(os.Getenv("EMBEDDING_BASE_URL"))
	if base == "" || strings.Contains(base+embedding, ",") {
		return nil, errors.New("set a single trusted RAG_INDEX_SOURCE_URL")
	}
	model := strings.TrimSpace(os.Getenv("EMBEDDING_MODEL"))
	if model == "" {
		model = "BAAI/bge-m3"
	}
	endpoints := base
	if embedding != "" {
		endpoints += "," + embedding
	}
	upstream, e := New(true, endpoints)
	if e != nil {
		return nil, e
	}
	d := &Docs{root: filepath.Join(data, "docs-cache"), base: base, model: model, upstream: upstream, embed: Provider{Base: embedding, Key: os.Getenv("EMBEDDING_API_KEY")}, status: blank("empty")}
	d.status.Model = &d.model
	if slot := d.current(); slot != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		dir := filepath.Join(d.root, slot)
		if pair, e := d.load(ctx, dir); e == nil {
			if raw, err := os.ReadFile(filepath.Join(dir, "docs-index.hash")); err == nil && validVersion(string(raw)) {
				d.publish(pair, string(raw), false)
				return d, nil
			}
		}
		d.status.Error = new("cached index invalid")
	}
	return d, nil
}
func (d *Docs) Close() {
	if d != nil {
		d.upstream.Close()
	}
}
func (d *Docs) Status() Status {
	if d == nil {
		return blank("disabled")
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.status
}
func (d *Docs) current() string {
	b, e := os.ReadFile(filepath.Join(d.root, "current"))
	if e == nil && (string(b) == "a" || string(b) == "b") {
		return string(b)
	}
	return ""
}
func (d *Docs) load(ctx context.Context, dir string) (map[string]*index, error) {
	pair := map[string]*index{}
	for _, lang := range []string{"zh", "en"} {
		idx, e := loadIndex(ctx, filepath.Join(dir, "docs-index."+lang+".sqlite"), d.model)
		if e != nil {
			return nil, e
		}
		pair[lang] = idx
	}
	if pair["zh"].Dim != pair["en"].Dim {
		return nil, invalidIndex
	}
	return pair, nil
}
func (d *Docs) publish(pair map[string]*index, version string, updated bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active = pair
	d.status.Source = "runtime-cache"
	d.status.Hash = &version
	d.status.Languages = map[string]language{"zh": pair["zh"].language, "en": pair["en"].language}
	if updated {
		d.status.Updated = new(time.Now().UTC())
	}
}
func (d *Docs) fetch(ctx context.Context, name string, max int64, w io.Writer) error {
	req, e := http.NewRequestWithContext(ctx, "GET", d.base+"/"+name, nil)
	if e != nil {
		return e
	}
	resp, e := d.upstream.client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > max {
		return invalidIndex
	}
	n, e := io.Copy(w, io.LimitReader(resp.Body, max+1))
	if e != nil || n > max {
		return invalidIndex
	}
	return nil
}
func validVersion(v string) bool {
	return v != "" && len(v) <= 256 && utf8.ValidString(v) && !strings.ContainsAny(v, "\r\n\x00")
}
func (d *Docs) version(ctx context.Context) (string, error) {
	var b strings.Builder
	if e := d.fetch(ctx, "docs-index.hash", 512, &b); e != nil {
		return "", e
	}
	v := strings.TrimSpace(b.String())
	if !validVersion(v) {
		return "", invalidIndex
	}
	return v, nil
}

// Treat the remote hash as a version marker, not a signature. Publish a
// validated pair by swapping one pointer; never overwrite the active slot.
func (d *Docs) install(ctx context.Context, version string) error {
	if e := os.MkdirAll(d.root, 0700); e != nil {
		return e
	}
	slot := "a"
	if d.current() == "a" {
		slot = "b"
	}
	dir, e := os.MkdirTemp(d.root, ".candidate-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{"docs-index.zh.sqlite", "docs-index.en.sqlite"} {
		f, e := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		err := d.fetch(ctx, name, maxIndex, f)
		if e = errors.Join(err, f.Sync(), f.Close()); e != nil {
			return e
		}
	}
	pair, e := d.load(ctx, dir)
	if e != nil {
		return e
	}
	if end, e := d.version(ctx); e != nil || end != version {
		return invalidIndex
	}
	if e = os.WriteFile(filepath.Join(dir, "docs-index.hash"), []byte(version), 0600); e != nil {
		return e
	}
	dst := filepath.Join(d.root, slot)
	if e = os.RemoveAll(dst); e != nil {
		return e
	}
	if e = os.Rename(dir, dst); e != nil {
		return e
	}
	marker, e := os.CreateTemp(d.root, ".current-")
	if e != nil {
		return e
	}
	defer os.Remove(marker.Name())
	_, e = marker.WriteString(slot)
	if e = errors.Join(e, marker.Sync(), marker.Close()); e != nil {
		return e
	}
	if e = os.Rename(marker.Name(), filepath.Join(d.root, "current")); e != nil {
		return e
	}
	d.publish(pair, version, true)
	return nil
}
func (d *Docs) Check(ctx context.Context, install bool) Status {
	d.refresh.Lock()
	defer d.refresh.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	version, e := d.version(ctx)
	state := d.Status()
	if e == nil && install && (state.Hash == nil || *state.Hash != version) {
		e = d.install(ctx, version)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.Checked = new(time.Now().UTC())
	d.status.Error = nil
	d.status.Latest = nil
	d.status.Remote = nil
	if version != "" {
		d.status.Remote = &version
		d.status.Latest = new(e == nil && d.status.Hash != nil && *d.status.Hash == version)
	}
	if e != nil {
		d.status.Error = new("index check or validation failed")
	}
	return d.status
}
