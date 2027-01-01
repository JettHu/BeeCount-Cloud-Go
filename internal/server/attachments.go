package server

import (
	"bytes"
	"github.com/disintegration/imaging"
	"image"
	"image/jpeg"

	"crypto/sha256"
	"database/sql"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"io"
	"mime"
	"net/http"
)

const maxAttachment = 10 << 20

func (s *server) upload(w http.ResponseWriter, r *http.Request, u session) M {
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachment+65536)
	require(r.ParseMultipartForm(maxAttachment+65536) == nil, 400)
	defer r.MultipartForm.RemoveAll()
	f, h, e := r.FormFile("file")
	require(e == nil, 422)
	defer f.Close()
	require(h.Size > 0 && h.Size <= maxAttachment, 413)
	data, e := io.ReadAll(f)
	check(e)
	kind := r.PostFormValue("mime_type")
	if kind == "" {
		kind = h.Header.Get("Content-Type")
	}
	if kind == "" {
		kind = http.DetectContentType(data)
	}
	kind, _, e = mime.ParseMediaType(kind)
	require(e == nil, 422)
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	if r.URL.Path != "/api/v1/attachments/upload" {
		return s.image(u, r.URL.Path == "/api/v1/profile/avatar", h.Filename, hash, data)
	}
	ext := r.PostFormValue("ledger_id")
	var file string
	s.tx(func(t *store.Tx) {
		l := lookup(t, ext, u.uid)
		require(l.role == "owner" || l.role == "editor", 403)
		file = saveAttachment(t, l.id, u.uid, h.Filename, kind, hash, data)
	})
	return M{"file_id": file, "sha256": hash, "ledger_id": ext, "size": len(data), "mime_type": kind, "file_name": h.Filename}
}

func saveAttachment(t *store.Tx, lid, user, name, kind, hash string, data []byte) string {
	var file string
	err := t.QueryRow("SELECT id FROM attachment_files WHERE ledger_id=? AND sha256=? AND attachment_kind='transaction'", lid, hash).Scan(&file)
	if err == nil {
		return file
	}
	if err != sql.ErrNoRows {
		check(err)
	}
	file = id()
	exec(t, "INSERT INTO attachment_files(id,ledger_id,user_id,sha256,size_bytes,mime_type,file_name,storage_path) VALUES(?,?,?,?,?,?,?,?)", file, lid, user, hash, len(data), kind, name, "sqlite:"+file)
	exec(t, "INSERT INTO attachment_blobs VALUES(?,?)", file, data)
	return file
}

func (s *server) exists(u session, b input) M {
	require(b.Hashes != nil && len(b.Hashes) <= 1000, 422)
	items := []M{}
	s.view(func(t *store.Tx) {
		l := lookup(t, b.Ledger, u.uid)
		for _, hash := range b.Hashes {
			var file, kind *string
			var size *int64
			e := t.QueryRow("SELECT id,mime_type,size_bytes FROM attachment_files WHERE ledger_id=? AND sha256=? AND attachment_kind='transaction'", l.id, hash).Scan(&file, &kind, &size)
			if e != sql.ErrNoRows {
				check(e)
			}
			items = append(items, M{"file_id": file, "sha256": hash, "exists": e == nil, "size": size, "mime_type": kind})
		}
	})
	return M{"items": items}
}
func (s *server) attachment(u session, file string) ([]byte, string) {
	var data []byte
	var kind string
	require(s.reads.QueryRowContext(s.ctx, `SELECT o.data,f.mime_type FROM attachment_files f JOIN attachment_blobs o ON o.id=f.id WHERE f.id=?1 AND (EXISTS(SELECT 1 FROM ledger_members m WHERE m.ledger_id=f.ledger_id AND m.user_id=?2)
 OR (f.attachment_kind='category_icon' AND (f.user_id=?2 OR EXISTS(SELECT 1 FROM user_category_projection c JOIN ledgers l ON l.user_id=c.user_id JOIN ledger_members m ON m.ledger_id=l.id WHERE c.user_id=f.user_id AND c.icon_cloud_file_id=f.id AND m.user_id=?2))))`, file, u.uid).Scan(&data, &kind) == nil, 404)
	return data, kind
}
func (s *server) download(w http.ResponseWriter, u session, file string) {
	data, kind := s.attachment(u, file)
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}

// Bound decoded pixels independently of the compressed upload limit.
func (q *request) thumbnail() (any, error) {
	var out bytes.Buffer
	func() {
		require(q.thumbnailMu.TryLock(), 503)
		defer q.thumbnailMu.Unlock()
		data, _ := q.attachment(q.u, q.param("file_id"))
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		require(err == nil && (format == "jpeg" || format == "png" || format == "gif"), 415)
		require(cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 16384 && cfg.Height <= 16384 && cfg.Width*cfg.Height <= 16_000_000, 413)
		img, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
		require(err == nil, 415)
		check(jpeg.Encode(&out, imaging.Fit(img, 640, 640, imaging.Linear), &jpeg.Options{Quality: 78}))
	}()
	q.w.Header().Set("Content-Type", "image/jpeg")
	q.w.Header().Set("Cache-Control", "private, no-store")
	q.w.Write(out.Bytes())
	return nil, nil
}
