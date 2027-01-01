package feed

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
)

type repo struct {
	items   []Item
	saved   int64
	failure error
}

func (r *repo) ReadFeed(Request) ([]Item, error) { return r.items, nil }
func (r *repo) SaveProgress(_ Request, _ string, id int64, _ string) error {
	r.saved = id
	return r.failure
}
func TestPage(t *testing.T) {
	q, e := Parse("u", url.Values{"limit": {"1"}, "restore_device_id": {"phone"}})
	if e != nil || !q.Restore {
		t.Fatal(q, e)
	}
	r := &repo{items: []Item{{ID: 2, Scope: "user"}, {ID: 3}}}
	p, e := Pull(r, q, "now")
	if e != nil || !p.More || p.Cursor != 2 || len(p.Changes) != 1 || r.saved != 2 || *p.Changes[0].Ledger != "__user_global__" {
		t.Fatal(p, e)
	}
	r.failure = errors.New("rollback")
	if _, e = Pull(r, q, "now"); e != r.failure {
		t.Fatal(e)
	}
	for _, s := range []string{"since=-1", "limit=0", "limit=5001", "device_id=a&restore_device_id=b"} {
		vals, _ := url.ParseQuery(s)
		if _, e := Parse("u", vals); e == nil {
			t.Fatal(s)
		}
	}
}

func TestSharedSnapshotAccountPrivacy(t *testing.T) {
	body := `{"accounts":[{"name":"cash","initialBalance":12345,"credit_limit":"private","cardLastFour":"private","note":"private","bankName":"private"}],"items":[{"note":"public"}]}`
	raw, _ := json.Marshal(map[string]string{"content": body})
	redacted, err := Redact(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"12345", "private"} {
		if strings.Contains(string(redacted), marker) {
			t.Fatal("personal field in shared snapshot")
		}
	}
	for _, marker := range []string{"cash", "public"} {
		if !strings.Contains(string(redacted), marker) {
			t.Fatal("lost shared field")
		}
	}
}
