package ai

import (
	"bytes"
	"context"
	"encoding/binary"
	"mime/multipart"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Probe struct {
	Provider   *Provider `json:"provider"`
	Capability string    `json:"capability"`
	Model      string    `json:"model"`
}
type Discover struct {
	Base       string `json:"baseUrl"`
	Key        string `json:"apiKey"`
	Protocol   string `json:"protocol"`
	ProviderID string `json:"providerId"`
}
type Result struct {
	Success   bool     `json:"success"`
	Code      *string  `json:"error_code"`
	Message   *string  `json:"error_message"`
	Latency   int64    `json:"latency_ms"`
	Preview   *string  `json:"preview,omitempty"`
	Models    *[]Model `json:"models,omitempty"`
	Supported *bool    `json:"list_supported,omitempty"`
}

func (r Result) fail(code, msg string) Result {
	r.Code = &code
	r.Message = &msg
	if code == "AI_DISCOVER_UNSUPPORTED" {
		r.Supported = new(false)
	}
	return r
}
func (r Result) upstream(status int) Result {
	code := "UNKNOWN"
	prefix := "AI_TEST_"
	if r.Supported != nil {
		prefix = "AI_DISCOVER_"
	}
	switch status {
	case 0:
		code = "NETWORK"
	case -1:
		code = "TIMEOUT"
	case 401, 403:
		code = "AUTH"
	case 429:
		code = "RATE_LIMITED"
		if r.Supported != nil {
			code = "QUOTA"
		}
	case 402:
		if r.Supported != nil {
			code = "QUOTA"
		}
	case 404, 405, 501, -2:
		if r.Supported != nil {
			code = "UNSUPPORTED"
		} else if status == 404 {
			code = "MODEL_NOT_FOUND"
		}
	}
	return r.fail(prefix+code, "Model service request failed")
}
func (s *Service) Test(ctx context.Context, in Probe) Result {
	r := Result{Preview: new("")}
	p := *in.Provider
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = p.model(in.Capability, "")
	}
	if clean(p.Base) == "" || str(p.Key) == "" {
		return r.fail("AI_TEST_MISSING_FIELDS", "apiKey or baseUrl empty")
	}
	if model == "" {
		return r.fail("AI_TEST_MISSING_FIELDS", in.Capability+" model not configured")
	}
	start := time.Now()
	var preview string
	var status int
	if in.Capability == "speech" {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		w.WriteField("model", model)
		f, _ := w.CreateFormFile("file", "silence.wav")
		wav := make([]byte, 44+32000)
		copy(wav, "RIFF")
		copy(wav[8:], "WAVEfmt ")
		copy(wav[36:], "data")
		for pos, n := range map[int]uint32{4: 32036, 16: 16, 20: 65537, 24: 16000, 28: 32000, 32: 16<<16 | 2, 40: 32000} {
			binary.LittleEndian.PutUint32(wav[pos:], n)
		}
		f.Write(wav)
		w.Close()
		data, st := s.send(ctx, p, "/audio/transcriptions", w.FormDataContentType(), buf.Bytes())
		status = st
		root, _ := data.(object)
		preview = str(root["text"])
	} else {
		var content any = "Reply with OK."
		if in.Capability == "vision" {
			content = imageMessage("Describe this image.", "image/png", "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
		}
		preview, status = s.chat(ctx, p, model, []object{{"role": "user", "content": content}}, false)
	}
	r.Latency = time.Since(start).Milliseconds()
	if status != 200 {
		return r.upstream(status)
	}
	r.Success = true
	chars := []rune(strings.ReplaceAll(preview, p.Key, "[redacted]"))
	r.Preview = new(string(chars[:min(len(chars), 200)]))
	return r
}
func imageMessage(text, mime, data string) []object {
	return []object{{"type": "text", "text": text}, {"type": "image_url", "image_url": object{"url": "data:" + mime + ";base64," + data}}}
}

var nonChat = regexp.MustCompile(`(?i)embed|rerank|moderation|text-to-image|dall-e|(^|[-_/])tts`)

func modelInfo(raw any) Model {
	meta, _ := raw.(object)
	id := str(raw)
	if id == "" {
		id = first(meta, "id", "model", "model_id", "name")
	}
	label := first(meta, "display_name", "displayName", "name")
	if label == "" {
		label = id
	}
	if id == "" || nonChat.MatchString(id+" "+label+" "+first(meta, "type", "sub_type")) {
		return Model{}
	}
	m := Model{ID: id, Display: label, Control: "unsupported", Efforts: []string{}}
	caps := map[string]bool{}
	inspect := func(token string) {
		switch strings.ToLower(token) {
		case "vision", "image", "image_input", "multimodal":
			caps["vision"] = true
		case "text", "chat", "completion":
			caps["text"] = true
		case "audio", "speech", "asr", "stt", "transcription":
			caps["speech"] = true
		case "tools", "tool", "function_calling", "chattools":
			caps["chatTools"] = true
			caps["text"] = true
		case "thinking", "reasoning":
			caps["thinking"] = true
			m.Control = "toggle"
		}
	}
	for _, key := range []string{"capabilities", "modalities", "input_modalities"} {
		switch x := meta[key].(type) {
		case []any:
			for _, v := range x {
				inspect(str(v))
			}
		case object:
			for k, v := range x {
				if v == true {
					inspect(k)
				}
			}
		}
	}
	low := strings.ToLower(id)
	if strings.Contains(low, "vision") || strings.Contains(low, "-vl") {
		caps["vision"] = true
	}
	if strings.Contains(low, "whisper") || strings.Contains(low, "asr") {
		caps["speech"] = true
	}
	if !caps["vision"] && !caps["speech"] {
		caps["text"] = true
	}
	for _, k := range []string{"text", "chatTools", "vision", "speech", "thinking"} {
		if caps[k] {
			m.Caps = append(m.Caps, k)
		}
	}
	return m
}
func modelPage(data any) ([]any, string, bool) {
	if items, ok := data.([]any); ok {
		return items, "", true
	}
	root, _ := data.(object)
	output, _ := root["output"].(object)
	var items []any
	var ok bool
	for _, v := range []any{root["data"], root["models"], output["models"], root["result"]} {
		if items, ok = v.([]any); ok {
			break
		}
	}
	if !ok {
		return nil, "", false
	}
	for _, o := range []object{root, output} {
		for _, k := range []string{"next_page_token", "nextPageToken", "next_page", "nextPage", "next_cursor", "nextCursor"} {
			if v := str(o[k]); v != "" {
				key := "cursor"
				if strings.Contains(strings.ToLower(k), "token") {
					key = "page_token"
				} else if (k == "next_page" || k == "nextPage") && strings.Trim(v, "0123456789") == "" {
					key = "page"
				}
				return items, "?" + key + "=" + url.QueryEscape(v), true
			}
		}
		if o["has_more"] == true || o["hasMore"] == true {
			if v := str(o["cursor"]); v != "" {
				return items, "?cursor=" + url.QueryEscape(v), true
			}
			v := first(o, "last_id", "lastId")
			if v == "" && len(items) > 0 {
				v = modelInfo(items[len(items)-1]).ID
			}
			if v != "" {
				return items, "?after=" + url.QueryEscape(v), true
			}
		}
	}
	return items, "", true
}
func (s *Service) Discover(ctx context.Context, in Discover) Result {
	r := Result{Models: new([]Model{}), Supported: new(true)}
	if in.Protocol == "onDevice" || in.ProviderID == "beecount_on_device" {
		return r.fail("AI_DISCOVER_UNSUPPORTED", "on-device provider does not support remote model discovery")
	}
	if clean(in.Base) == "" || str(in.Key) == "" {
		return r.fail("AI_DISCOVER_MISSING_FIELDS", "baseUrl or apiKey empty")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	start := time.Now()
	seen := map[string]bool{}
	pages := map[string]bool{}
	query := ""
	models := []Model{}
	for range 5 {
		pages[query] = true
		data, status := s.send(ctx, Provider{Base: in.Base, Key: in.Key}, "/models"+query, "", nil)
		r.Latency = time.Since(start).Milliseconds()
		if status != 200 {
			return r.upstream(status)
		}
		items, next, ok := modelPage(data)
		if !ok {
			return r.upstream(-2)
		}
		for _, item := range items {
			m := modelInfo(item)
			if m.ID != "" && !seen[m.ID] {
				seen[m.ID] = true
				models = append(models, m)
			}
		}
		if next == "" || pages[next] {
			break
		}
		query = next
	}
	slices.SortStableFunc(models, func(a, b Model) int { return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID)) })
	r.Success = true
	r.Models = &models
	return r
}
