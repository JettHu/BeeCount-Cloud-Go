package ai

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestEgress(t *testing.T) {
	if s, e := New(false, "bad"); s != nil || e != nil {
		t.Fatal("disabled client initialized")
	}
	for _, url := range []string{"", "http://models.invalid", "https://a@models.invalid", "https://models.invalid?key=x", "https://models.invalid/#frag"} {
		if _, e := New(true, url); e == nil {
			t.Fatal("unsafe URL", url)
		}
	}
	var calls atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Redirect(w, r, "/redirected", 302) }))
	defer peer.Close()
	s, e := New(true, peer.URL+"/v1")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, base := range []string{peer.URL, peer.URL + "/v1", peer.URL + "/v1/other"} {
		if s.Discover(t.Context(), Discover{Base: base, Key: "fixture"}).Success {
			t.Fatal("unexpected upstream success")
		}
	}
	if calls.Load() != 1 {
		t.Fatal("redirect followed or path mismatch", calls.Load())
	}
	for range 30 {
		if !s.Begin("one", "probe") {
			t.Fatal("early rate limit")
		}
		s.End()
	}
	if s.Begin("one", "probe") || !s.Begin("two", "probe") {
		t.Fatal("wrong rate scope")
	}
	s.End()
}
func TestBinding(t *testing.T) {
	p := Provider{Text: "legacy", Saved: []Model{{ID: "image", Caps: []string{"vision"}}, {ID: "other", Caps: []string{"text"}}}}
	if p.model("text", "image") != "legacy" || p.model("text", "other") != "other" || p.model("vision", "") != "image" {
		t.Fatal("unexpected binding fallback")
	}
}
