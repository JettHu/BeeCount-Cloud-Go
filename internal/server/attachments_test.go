package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAttachmentPersistence(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("a", 50)
	s := open(dir, key)
	defer func() { s.Close() }()
	register := func(email string) string {
		return call(t, s, "", "/auth/register", M{"email": email, "password": "testpass"}, 200)["access_token"].(string)
	}
	access, other := register("one@example.org"), register("two@example.org")
	call(t, s, access, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Home", "currency": "CNY"}, 200)
	data := []byte{0, 1, 2, 0xff}
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	check(form.WriteField("ledger_id", "family"))
	part, e := form.CreateFormFile("file", "test.bin")
	check(e)
	_, e = part.Write(data)
	check(e)
	check(form.Close())
	req := httptest.NewRequest("POST", "/api/v1/attachments/upload", &buf)
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var out M
	check(json.Unmarshal(w.Body.Bytes(), &out))
	check(s.Close())
	s = open(dir, key)
	get := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/attachments/"+out["file_id"].(string), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}
	if get(other).Code != 404 || !bytes.Equal(get(access).Body.Bytes(), data) {
		t.Fatal("object isolation or persistence")
	}
}

func TestMobileImages(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("k", 50))
	defer s.Close()
	register := func(email string) M {
		return call(t, s, "", "/auth/register", M{"email": email, "password": "temporary"}, 200)
	}
	owner, member := register("images@example.org"), register("other@example.org")
	access, other := owner["access_token"].(string), member["access_token"].(string)
	var img bytes.Buffer
	check(png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	upload := func(path string) M {
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		part, e := form.CreateFormFile("file", "icon.png")
		check(e)
		_, e = part.Write(img.Bytes())
		check(e)
		check(form.WriteField("mime_type", "image/png"))
		check(form.Close())
		req := httptest.NewRequest("POST", "/api/v1/"+path, &buf)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+access)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		var m M
		check(json.Unmarshal(w.Body.Bytes(), &m))
		return m
	}
	photo := upload("profile/avatar")
	icon := upload("attachments/category-icons/upload")
	if icon["ledger_id"] != "" || icon["file_id"] != upload("attachments/category-icons/upload")["file_id"] {
		t.Fatal(icon)
	}
	paths := []string{photo["avatar_url"].(string), "/api/v1/attachments/" + icon["file_id"].(string)}
	get := func(token string, status int) {
		for _, path := range paths {
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != status || status == 200 && !bytes.Equal(w.Body.Bytes(), img.Bytes()) {
				t.Fatal(path, w.Code, status)
			}
		}
	}
	get(access, 200)
	get(other, 404)
	call(t, s, access, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	call(t, s, access, "/write/ledgers/family/categories", M{"name": "Food", "kind": "expense", "icon_cloud_file_id": icon["file_id"]}, 200)
	code := call(t, s, access, "/ledgers/family/invites", M{"role": "viewer"}, 201)["code"].(string)
	call(t, s, other, "/invites/"+code+"/accept", M{}, 200)
	get(other, 200)
	call(t, s, access, "/ledgers/family/members/"+member["user"].(M)["id"].(string), nil, 204)
	get(other, 404)
}
