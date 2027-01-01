package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/ai"
)

const maxDraftImage = 5 << 20

func (q *request) parseImage() (any, error) {
	r := q.r
	r.Body = http.MaxBytesReader(q.w, r.Body, maxDraftImage+65536)
	if err := r.ParseMultipartForm(maxDraftImage + 65536); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return aiError(413, "AI_IMAGE_TOO_LARGE")
		}
		return nil, problem(422)
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("image")
	require(err == nil, 422)
	defer file.Close()
	if header.Size > maxDraftImage {
		return aiError(413, "AI_IMAGE_TOO_LARGE")
	}
	kind, _, _ := mime.ParseMediaType(header.Header.Get("Content-Type"))
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return aiError(400, "AI_IMAGE_TYPE_INVALID")
	}
	data, e := io.ReadAll(file)
	check(e)
	if http.DetectContentType(data) != kind {
		return aiError(400, "AI_IMAGE_TYPE_INVALID")
	}
	locale := r.PostForm.Get("locale")
	if locale == "" {
		locale = "zh"
	}
	require(len(locale) <= 32, 422)
	return q.parseDrafts(ai.Input{Ledger: r.PostForm.Get("ledger_id"), Locale: locale, Image: data, MIME: kind})
}

type draftImage struct {
	owner, ledger, mime string
	data                []byte
	until               time.Time
	reserved            bool
}
type imageCache struct {
	mu    sync.Mutex
	items map[string]*draftImage
}

func (c *imageCache) purge(clock time.Time) {
	for key, v := range c.items {
		if !v.reserved && !clock.Before(v.until) {
			delete(c.items, key)
		}
	}
}
func (c *imageCache) expire(clock time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purge(clock)
}
func (c *imageCache) add(uid string, in ai.Input, clock time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purge(clock)
	if c.items == nil {
		c.items = map[string]*draftImage{}
	}
	n, own := len(in.Image), len(in.Image)
	for _, v := range c.items {
		n += len(v.data)
		if v.owner == uid {
			own += len(v.data)
		}
	}
	if n > 24<<20 || own > 10<<20 || len(c.items) >= 128 {
		return ""
	}
	key := strings.ReplaceAll(id(), "-", "")
	c.items[key] = &draftImage{owner: uid, ledger: in.Ledger, mime: in.MIME, data: in.Image, until: clock.Add(30 * time.Minute)}
	return key
}

// Reserve only after membership and idempotency checks. Failed writes release
// the image for retry; another user or ledger cannot claim the bytes.
func (c *imageCache) reserve(key, uid, ext string, clock time.Time) (*draftImage, func(bool)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purge(clock)
	v := c.items[key]
	if v == nil || v.reserved || v.owner != uid || v.ledger != "" && v.ledger != ext {
		return nil, nil
	}
	v.reserved = true
	return v, func(ok bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if ok {
			delete(c.items, key)
		} else {
			v.reserved = false
		}
	}
}
