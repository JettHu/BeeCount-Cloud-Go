package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/ai"
	"testing"
	"time"
)

func TestImageReservation(t *testing.T) {
	var c imageCache
	clock := time.Now()
	in := ai.Input{Ledger: "a", Image: []byte("test")}
	key := c.add("owner", in, clock)
	if key == "" {
		t.Fatal("cache full")
	}
	for _, bad := range [][2]string{{"other", "a"}, {"owner", "b"}} {
		if v, _ := c.reserve(key, bad[0], bad[1], clock); v != nil {
			t.Fatal("cross-scope access")
		}
	}
	v, finish := c.reserve(key, "owner", "a", clock)
	if v == nil {
		t.Fatal("lost original")
	}
	if v, _ := c.reserve(key, "owner", "a", clock); v != nil {
		t.Fatal("concurrent reservation")
	}
	finish(false)
	_, finish = c.reserve(key, "owner", "a", clock)
	finish(true)
	if v, _ := c.reserve(key, "owner", "a", clock); v != nil {
		t.Fatal("used twice")
	}
	key = c.add("owner", in, clock)
	if v, _ := c.reserve(key, "owner", "a", clock.Add(30*time.Minute)); v != nil {
		t.Fatal("expired image")
	}
}
func TestImageRollback(t *testing.T) {
	t.Setenv("BC_AI_ENABLED", "1")
	t.Setenv("BC_AI_BASE_URLS", "https://models.invalid/v1")
	s, token := fixture(t)
	user := s.verify(token)
	key := s.draftImages.add(user.uid, ai.Input{Ledger: "family", MIME: "image/png", Image: []byte("fixture")}, time.Now())
	body := M{"attach_image_id": key, "auto_ai_tag": false, "transactions": []M{purchase("test"), {}}}
	call(t, s, token, writePath+"/batch", body, 422)
	var n int
	check(s.db.QueryRow("SELECT count(*) FROM attachment_files").Scan(&n))
	if n != 0 {
		t.Fatal("partial attachment")
	}
	body["transactions"] = []M{purchase("test")}
	if call(t, s, token, writePath+"/batch", body, 200)["attachment_id"] == nil {
		t.Fatal("rollback consumed image")
	}
}
