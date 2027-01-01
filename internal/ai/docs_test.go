package ai

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHybridSearch(t *testing.T) {
	idx := index{chunks: []chunk{
		{Content: "unrelated", vector: []float32{1, 0}},
		{Source: Source{Title: "共享账本"}, vector: []float32{0, 1}},
	}}
	if idx.search("共享账本", []float64{1, 0})[0].Title != "" {
		t.Fatal("legacy index must use vectors only")
	}
	idx.lexical = true
	if idx.search("共享账本", []float64{1, 0})[0].Title != "共享账本" {
		t.Fatal("title match not fused")
	}
	if len(idx.search("ab", []float64{0, 0})) != 0 {
		t.Fatal("unexpected hit")
	}
}

func TestDocsRestart(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "docs-cache")
	dir := filepath.Join(cache, "b")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.MkdirAll(dir, 0700))
	check(os.WriteFile(filepath.Join(cache, "current"), []byte("b"), 0600))
	check(os.WriteFile(filepath.Join(dir, "docs-index.hash"), []byte("local"), 0600))
	for _, lang := range []string{"zh", "en"} {
		db, e := sql.Open("sqlite3", filepath.Join(dir, "docs-index."+lang+".sqlite"))
		check(e)
		_, e = db.Exec(`CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT);
  INSERT INTO meta VALUES('embedding_model','fixture'),('dim','1');
  CREATE TABLE chunks(id INTEGER PRIMARY KEY,content TEXT,doc_path TEXT,doc_title TEXT,section TEXT,url TEXT,vector BLOB);
  INSERT INTO chunks VALUES(1,'sample','docs','Title',NULL,'/docs',X'0000803F')`)
		check(e)
		check(db.Close())
	}
	t.Setenv("BC_RAG_ENABLED", "1")
	t.Setenv("RAG_INDEX_SOURCE_URL", "https://docs.example.org")
	t.Setenv("EMBEDDING_BASE_URL", "")
	for _, model := range []string{"fixture", "wrong"} {
		t.Setenv("EMBEDDING_MODEL", model)
		d, e := NewDocs(root, &Service{})
		check(e)
		d.Close()
		if (d.Status().Hash != nil) != (model == "fixture") {
			t.Fatal(d.Status())
		}
	}
}

func TestAskStreamFailureAndCancel(t *testing.T) {
	for _, abort := range []bool{false, true} {
		stopped := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(stopped)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
			w.(http.Flusher).Flush()
			if abort {
				select {
				case <-r.Context().Done():
				case <-time.After(3 * time.Second):
					t.Error("provider request not canceled")
				}
			}
		}))
		a := Answer{service: &Service{client: srv.Client()}, provider: Provider{Base: srv.URL}}
		events := ""
		a.Stream(t.Context(), func(o object) bool { events += str(o["type"]); return !abort })
		<-stopped
		srv.Close()
		if abort && events != "chunk" || !abort && events != "chunkerror" {
			t.Fatal(events)
		}
	}
}
