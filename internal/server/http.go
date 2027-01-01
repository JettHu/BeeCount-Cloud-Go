package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	domain "github.com/JettHu/BeeCount-Cloud-Go/internal/ledger"
)

func (app *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.EscapedPath() == "/api/v1/mcp/" {
		r.URL.Path = "/api/v1/mcp"
		r.URL.RawPath = ""
	}
	// Do not let ServeMux redirect noncanonical writes or decode a slash into an ID.
	if path.Clean(r.URL.Path) != r.URL.Path || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		app.writeError(w, problem(404))
		return
	}
	app.mux.ServeHTTP(w, r)
}

func (p problem) Error() string  { return http.StatusText(int(p)) }
func (a apiError) Error() string { return a.detail }

// Missing fields are named without echoing request bodies or credentials.
type missingFields []M

func (missingFields) Error() string { return "Validation error" }
func missing(source string, input any, names ...string) missingFields {
	var fields missingFields
	for _, name := range names {
		fields = append(fields, M{"type": "missing", "loc": []string{source, name}, "msg": "Field required", "input": input})
	}
	return fields
}

func (s *server) writeError(w http.ResponseWriter, err error) int {
	return s.respondError(w, err, "")
}
func (q *request) endpointError(err error) int {
	// Only classify authorization errors after the session and device match.
	code := ""
	if q.u.uid != "" {
		switch {
		case err == problem(403):
			path := strings.TrimPrefix(q.r.URL.Path, "/api/v1/")
			if strings.HasPrefix(path, "admin/backup/") {
				code = "ADMIN_FORBIDDEN"
			} else if strings.HasPrefix(path, "admin/") {
				code = "AUTH_INSUFFICIENT_SCOPE"
			}
		case err == problem(404) && strings.HasPrefix(q.r.URL.Path, "/api/v1/attachments/"):
			code = "ATTACHMENT_NOT_FOUND"
		}
	}
	return q.respondError(q.w, err, code)
}
func (s *server) respondError(w http.ResponseWriter, err error, code string) int {
	if failure, ok := errors.AsType[modelFailure](err); ok {
		return failure.write(w)
	}
	status := 500
	detail := ""
	fields, invalid := errors.AsType[missingFields](err)
	if invalid {
		status, detail, code = 422, fields.Error(), "VALIDATION_ERROR"
	} else if p, ok := errors.AsType[problem](err); ok {
		status = int(p)
	} else if e, ok := errors.AsType[apiError](err); ok {
		status = e.status
		detail = e.detail
	} else {
		switch err {
		case domain.ErrMissing, domain.ErrTarget:
			status = 404
		case domain.ErrAlready, domain.ErrConflict:
			status = 409
		case domain.ErrEmpty:
			status = 400
		case domain.ErrInvalid:
			status = 422
		case context.Canceled, context.DeadlineExceeded:
			status = 408
		default:
			log.Printf("handler failed: %T", err)
		}
		if status != 500 {
			detail = err.Error()
		}
	}
	if detail == "" {
		detail = http.StatusText(status)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if code == "" {
		code = strings.ToUpper(strings.ReplaceAll(detail, " ", "_"))
	}
	body := M{"detail": detail, "error": M{"code": code, "message": detail, "request_id": id()}}
	if invalid {
		body["validation"] = fields
	}
	json.NewEncoder(w).Encode(body)
	return status
}

type request struct {
	*server
	w http.ResponseWriter
	r *http.Request
	u session
	b input
}
type endpoint func(*request) (any, error)

func (q *request) parts() []string {
	return strings.Split(strings.TrimPrefix(q.r.URL.Path, "/api/v1/"), "/")
}
func (q *request) param(name string) string { return q.r.PathValue(name) }

func (app *server) bind(pattern string, public bool, fn endpoint) {
	app.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		s := &server{shared: app.shared, ctx: r.Context()}
		q := request{server: s, w: w, r: r}
		if r.URL.Path != "/ws" {
			s.metrics.requests.Add(1)
		}
		status := 200
		defer func() {
			if v := recover(); v != nil {
				err, ok := v.(error)
				if !ok {
					err = errors.New("unexpected handler panic")
				}
				status = q.endpointError(err)
			}
			q.observe(status)
		}()
		if err := q.serve(public, fn); err != nil {
			status = q.endpointError(err)
		}
	})
}
func (q *request) serve(public bool, fn endpoint) error {
	r, w := q.r, q.w
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	b := &q.b
	// Record only the direct peer. Forwarded headers require an explicit proxy trust policy.
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && net.ParseIP(host) != nil {
		b.RemoteIP = host
	}
	if (r.Method == "POST" || r.Method == "PATCH" || r.Method == "DELETE" && strings.HasPrefix(path, "write/")) && r.ContentLength != 0 && path != "attachments/upload" && path != "attachments/category-icons/upload" && path != "profile/avatar" && path != "import/upload" && path != "admin/backups/upload-db" && !strings.HasPrefix(path, "ai/") {
		var raw json.RawMessage
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&raw) != nil || json.Unmarshal(raw, b) != nil {
			return problem(400)
		}
		if strings.HasPrefix(path, "admin/") || strings.HasPrefix(path, "write/") || strings.HasPrefix(path, "import/") || strings.HasPrefix(path, "profile/") || strings.HasSuffix(path, "/recurring-rules") {
			if json.Unmarshal(raw, &b.Raw) != nil {
				return problem(422)
			}
		}
	}

	if !public {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			return problem(404)
		}
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return problem(401)
		}
		u, errAuth := q.authenticate(raw)
		if errAuth != nil {
			return errAuth
		}
		device := r.Header.Get("X-Device-ID")
		if device != "" && device != u.device {
			return problem(403)
		}
		if strings.HasPrefix(path, "invites/") {
			if !q.invites.allow(u.uid, time.Now()) {
				return problem(429)
			}
		}
		q.touch(u)
		q.u = u

	}
	if r.Method == http.MethodHead {
		return problem(405)
	}
	out, err := fn(q)
	if err != nil {
		return err
	}
	if out == nil && r.Method != "DELETE" {
		return nil
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "DELETE" && !strings.HasPrefix(path, "admin/users/") && !strings.HasPrefix(path, "import/") && !strings.HasPrefix(path, "write/") {
		w.WriteHeader(204)
		return nil
	}
	if r.Method == "POST" && (strings.HasSuffix(path, "/invites") || path == "admin/backup/remotes" || path == "admin/backup/schedules" || path == "admin/users" || path == "profile/pats") {
		w.WriteHeader(201)
	}
	if r.Method == "POST" && strings.HasPrefix(path, "admin/backup/") && (strings.HasSuffix(path, "/run-now") || strings.HasSuffix(path, "/prepare-restore")) {
		w.WriteHeader(202)
	}
	if e := json.NewEncoder(w).Encode(out); e != nil {
		log.Printf("write response: %T", e)
	}
	return nil
}
