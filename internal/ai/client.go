// Package ai implements optional, operator-approved model requests.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Service struct {
	bases   map[string]bool
	client  *http.Client
	slots   chan struct{}
	mu      sync.Mutex
	windows map[string][]time.Time
	swept   time.Time
}

// New accepts complete operator-supplied base URLs, including the API prefix.
// End users cannot change the host, port or prefix. No redirects or proxies.
func New(enabled bool, allow string) (*Service, error) {
	if !enabled {
		return nil, nil
	}
	s := &Service{bases: map[string]bool{}, slots: make(chan struct{}, 4), windows: map[string][]time.Time{}}
	for base := range strings.SplitSeq(allow, ",") {
		base = clean(base)
		u, e := url.Parse(base)
		if e != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(base, "?#%\\") || u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")) {
			return nil, errors.New("BC_AI_BASE_URLS requires explicit HTTPS or HTTP loopback URLs")
		}
		s.bases[base] = true
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	s.client = &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return s, nil
}
func clean(v string) string { return strings.TrimRight(strings.TrimSpace(v), "/") }
func (s *Service) Close() {
	if s != nil {
		s.client.CloseIdleConnections()
	}
}
func (s *Service) Begin(user, route string) bool {
	select {
	case s.slots <- struct{}{}:
	default:
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	since := now.Add(-time.Minute)
	if s.swept.Before(since) {
		for k, v := range s.windows {
			if v[len(v)-1].Before(since) {
				delete(s.windows, k)
			}
		}
		s.swept = now
	}
	k := user + "/" + route
	times := s.windows[k]
	for len(times) > 0 && times[0].Before(since) {
		times = times[1:]
	}
	if len(times) >= 30 {
		s.End()
		return false
	}
	s.windows[k] = append(times, now)
	return true
}
func (s *Service) End() { <-s.slots }

type object = map[string]any

type Model struct {
	ID       string   `json:"id"`
	Display  string   `json:"displayName"`
	Caps     []string `json:"capabilities"`
	Control  string   `json:"thinkingControl"`
	Efforts  []string `json:"supportedEfforts"`
	Verified bool     `json:"verified"`
}
type Provider struct {
	ID       string  `json:"id"`
	Key      string  `json:"apiKey"`
	Base     string  `json:"baseUrl"`
	Protocol string  `json:"protocol"`
	Text     string  `json:"textModel"`
	Vision   string  `json:"visionModel"`
	Audio    string  `json:"audioModel"`
	Saved    []Model `json:"savedModels"`
}

func (p Provider) model(kind, preferred string) string {
	legacy := p.Text
	switch kind {
	case "vision":
		legacy = p.Vision
	case "speech":
		legacy = p.Audio
	case "chat":
		kind = "text"
	}
	legacy = strings.TrimSpace(legacy)
	if preferred != "" && (preferred == legacy || legacy == "" && len(p.Saved) == 0) {
		return preferred
	}
	for _, m := range p.Saved {
		for _, cap := range m.Caps {
			if cap == kind || kind == "text" && cap == "chatTools" {
				if preferred == m.ID {
					return preferred
				}
				if legacy == "" {
					legacy = m.ID
				}
			}
		}
	}
	return legacy
}

// Do not return upstream error bodies, credentials or URLs to the caller.
func (s *Service) send(ctx context.Context, p Provider, suffix, content string, body []byte) (any, int) {
	base := clean(p.Base)
	if !s.bases[base] || strings.TrimSpace(p.Key) == "" {
		return nil, 0
	}
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, e := http.NewRequestWithContext(ctx, method, base+suffix, bytes.NewReader(body))
	if e != nil {
		return nil, 0
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(p.Key))
	req.Header.Set("Accept", "application/json")
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	resp, e := s.client.Do(req)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			return nil, -1
		}
		return nil, 0
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode
	}
	const maxSize = 2 << 20
	data, e := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	var out any
	if e != nil || len(data) > maxSize || json.Unmarshal(data, &out) != nil {
		return nil, -2
	}
	return out, 200
}
func str(v any) string { a, _ := v.(string); return strings.TrimSpace(a) }
func first(o object, keys ...string) string {
	for _, k := range keys {
		if s := str(o[k]); s != "" {
			return s
		}
	}
	return ""
}
func (s *Service) chat(ctx context.Context, p Provider, model string, messages []object, structured bool) (string, int) {
	payload := object{"model": model, "messages": messages, "stream": false}
	if structured {
		payload["response_format"] = object{"type": "json_object"}
	}
	b, _ := json.Marshal(payload)
	data, status := s.send(ctx, p, "/chat/completions", "application/json", b)
	root, _ := data.(object)
	choices, _ := root["choices"].([]any)
	if len(choices) == 0 {
		return "", status
	}
	choice, _ := choices[0].(object)
	msg, _ := choice["message"].(object)
	return first(msg, "content", "reasoning_content"), status
}
