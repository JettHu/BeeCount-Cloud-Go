package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/robfig/cron/v3"
)

type destination struct {
	ID        int               `json:"id"`
	Name      string            `json:"name"`
	Backend   string            `json:"backend_type"`
	Encrypted bool              `json:"encrypted"`
	Config    map[string]string `json:"config_summary"`
	Created   string            `json:"created_at"`
	Tested    *string           `json:"last_test_at"`
	OK        *bool             `json:"last_test_ok"`
	Error     *string           `json:"last_test_error"`
}
type plan struct {
	ID          int        `json:"id"`
	Name        string     `json:"name"`
	Cron        string     `json:"cron_expr"`
	Days        int        `json:"retention_days"`
	Attachments bool       `json:"include_attachments"`
	Enabled     bool       `json:"enabled"`
	Remotes     []int      `json:"remote_ids"`
	Created     string     `json:"created_at"`
	Next        *time.Time `json:"next_run_at"`
	Last        *string    `json:"last_run_at"`
	Status      *string    `json:"last_run_status"`
}
type jobTarget struct {
	ID       int     `json:"id"`
	Remote   int     `json:"remote_id"`
	Name     string  `json:"remote_name"`
	Status   string  `json:"status"`
	Started  string  `json:"started_at"`
	Finished *string `json:"finished_at"`
	Bytes    int64   `json:"bytes_transferred"`
	Error    *string `json:"error_message"`
}
type job struct {
	ID       int         `json:"id"`
	Schedule int         `json:"schedule_id"`
	Name     string      `json:"schedule_name"`
	Started  string      `json:"started_at"`
	Finished *string     `json:"finished_at"`
	Status   string      `json:"status"`
	File     string      `json:"backup_filename"`
	Bytes    int64       `json:"bytes_total"`
	Error    *string     `json:"error_message"`
	Log      *string     `json:"log_text"`
	Targets  []jobTarget `json:"targets"`
}
type preparation struct {
	ID       int     `json:"run_id"`
	Phase    string  `json:"phase"`
	Started  string  `json:"started_at"`
	Finished *string `json:"finished_at"`
	Bytes    int64   `json:"bytes_total"`
	Received int64   `json:"bytes_downloaded"`
	Error    *string `json:"error_message"`
	Path     *string `json:"extracted_path"`
	Remote   int     `json:"source_remote_id"`
	Name     string  `json:"source_remote_name"`
	File     string  `json:"backup_filename"`
}

type records struct {
	t     *store.Tx
	owner string
}

func (c records) newID(kind string) int {
	return int(exec(c.t, "INSERT INTO backup_records(owner,kind,body) VALUES(?,?,'{}')", c.owner, kind))
}
func (c records) save(n int, v any) {
	exec(c.t, "UPDATE backup_records SET body=? WHERE owner=? AND id=?", encoded(v), c.owner, n)
}
func (c records) remove(n int) {
	exec(c.t, "DELETE FROM backup_records WHERE owner=? AND id=?", c.owner, n)
}
func loadRecord[T any](c records, kind string, n int) T {
	var data string
	var result T
	err := c.t.QueryRow("SELECT body FROM backup_records WHERE owner=? AND kind=? AND id=?", c.owner, kind, n).Scan(&data)
	require(err != sql.ErrNoRows, 404)
	check(err)
	check(json.Unmarshal([]byte(data), &result))
	return result
}
func allRecords[T any](c records, kind string) []T {
	rows, e := c.t.Query("SELECT body FROM backup_records WHERE owner=? AND kind=? ORDER BY id DESC", c.owner, kind)
	check(e)
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var b []byte
		var v T
		check(rows.Scan(&b))
		check(json.Unmarshal(b, &v))
		out = append(out, v)
	}
	check(rows.Err())
	return out
}
func (c records) prep(n int) int {
	var k int
	check(c.t.QueryRow("SELECT coalesce(max(id),0) FROM backup_records WHERE owner=? AND kind='restores' AND json_extract(body,'$.run_id')=?", c.owner, n).Scan(&k))
	return k
}
func (c records) busy() bool {
	var b bool
	check(c.t.QueryRow("SELECT EXISTS(SELECT 1 FROM backup_records WHERE (kind='runs' AND json_extract(body,'$.status')='running') OR (kind='restores' AND json_extract(body,'$.phase')='downloading'))").Scan(&b))
	return b
}
func (s *server) registerManaged() {
	for _, p := range []string{
		"GET rclone-config", "GET remotes", "POST remotes", "PATCH remotes/{remote_id}", "DELETE remotes/{remote_id}", "POST remotes/{remote_id}/test", "GET remotes/{remote_id}/reveal",
		"GET schedules", "POST schedules", "PATCH schedules/{schedule_id}", "DELETE schedules/{schedule_id}", "POST schedules/{schedule_id}/run-now",
		"GET runs", "GET runs/{run_id}", "POST runs/{run_id}/prepare-restore", "GET restores", "GET restores/{run_id}", "DELETE restores/{run_id}",
	} {
		method, path, _ := strings.Cut(p, " ")
		s.api(method+" admin/backup/"+path, (*request).managed)
	}
}

func (q *request) managed() (any, error) {
	parts := q.parts()
	kind := parts[2]
	n := 0
	if len(parts) > 3 {
		var err error
		n, err = strconv.Atoi(parts[3])
		require(err == nil && n > 0, 422)
	}
	var out any
	var probe *destination
	var text strings.Builder
	q.tx(func(t *store.Tx) {
		require(q.adminScope(t), 403)
		c := records{t, q.u.uid}
		if q.r.Method != "GET" || len(parts) == 5 || kind == "rclone-config" {
			exec(t, "INSERT INTO audit_logs(user_id,action,metadata_json) VALUES(?,?,?)", q.u.uid, "backup_"+kind, encoded(M{"id": n, "method": q.r.Method}))
		}
		switch kind {
		case "rclone-config":
			for _, d := range allRecords[destination](c, "remotes") {
				if d.Backend == "local" {
					fmt.Fprintf(&text, "[%s]\ntype = local\n\n", d.Name)
				} else {
					fmt.Fprintf(&text, "# %s managed externally\n", d.Name)
				}
			}
		case "remotes":
			if len(parts) == 5 && parts[4] == "test" {
				d := loadRecord[destination](c, kind, n)
				probe = &d
				return
			}
			out = q.remoteAction(c, n)
		case "schedules":
			out = q.planAction(c, n)
		case "runs":
			if n == 0 {
				p := q.r.URL.Query()
				limit, offset := bounded(p, "limit", 50, 1, 500), bounded(p, "offset", 0, 0, 1<<30)
				sid := bounded(p, "schedule_id", 0, 1, 1<<30)
				jobs := allRecords[job](c, kind)
				if sid > 0 {
					jobs = slices.DeleteFunc(jobs, func(j job) bool { return j.Schedule != sid })
				}
				out = M{"items": jobs[min(offset, len(jobs)):min(offset+limit, len(jobs))], "total": len(jobs)}
				return
			}
			j := loadRecord[job](c, kind, n)
			if q.r.Method == "GET" {
				out = j
				return
			}
			require(q.archives.Enabled(), 503)
			require(j.Status == "succeeded" || j.Status == "partial", 400)
			require(!c.busy() && c.prep(n) == 0, 409)
			for _, target := range j.Targets {
				if target.Status == "succeeded" {
					r := preparation{ID: n, Started: now(), Phase: "downloading", File: j.File, Bytes: j.Bytes, Remote: target.Remote, Name: target.Name}
					c.save(c.newID("restores"), r)
					out = r
					return
				}
			}
			panic(problem(409))
		case "restores":
			if n == 0 {
				out = M{"items": allRecords[preparation](c, kind)}
				return
			}
			k := c.prep(n)
			r := loadRecord[preparation](c, kind, k)
			if q.r.Method == "DELETE" {
				require(r.Phase != "downloading", 409)
				check(q.archives.Remove(r.File, true))
				c.remove(k)
				return
			}
			out = r
		}
	})
	if probe != nil {
		alias := ""
		if probe.Backend != "local" {
			alias = probe.Name
		}
		ok := q.archives.Probe(q.ctx, alias) == nil
		stamp := now()
		probe.Tested = &stamp
		probe.OK = &ok
		if !ok {
			probe.Error = new("storage check failed")
		} else {
			probe.Error = nil
		}
		q.tx(func(t *store.Tx) {
			require(q.adminScope(t), 403)
			c := records{t, q.u.uid}
			loadRecord[destination](c, "remotes", n)
			c.save(n, probe)
		})
		out = M{"ok": ok, "error": probe.Error, "listing": []string{}}
	}
	if kind == "rclone-config" {
		q.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		q.w.Header().Set("Content-Disposition", `attachment; filename="rclone.conf"`)
		_, e := q.w.Write([]byte(text.String()))
		return nil, e
	}
	if q.r.Method == "POST" && len(parts) == 5 && probe == nil {
		signal(q.backupWake)
	}
	return out, nil
}

var remoteName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}$")

func (q *request) remoteAction(c records, n int) any {
	const kind = "remotes"
	if n == 0 && q.r.Method == "GET" {
		return allRecords[destination](c, kind)
	}
	var d destination
	if n > 0 {
		d = loadRecord[destination](c, kind, n)
		switch q.r.Method {
		case "GET":
			return M{"id": n, "name": d.Name, "backend_type": d.Backend, "encrypted": true, "config": M{}, "age_passphrase": ""}
		case "DELETE":
			for _, p := range allRecords[plan](c, "schedules") {
				require(!slices.Contains(p.Remotes, n), 409)
			}
			for _, j := range allRecords[job](c, "runs") {
				for _, v := range j.Targets {
					ensure(v.Remote != n, 409, "target referenced by backup history")
				}
			}
			c.remove(n)
			return nil
		}
	}
	var b struct {
		Name      string
		Backend   string `json:"backend_type"`
		Config    map[string]string
		Pass      string `json:"age_passphrase"`
		Encrypted *bool
	}
	require(json.Unmarshal([]byte(encoded(q.b.Raw)), &b) == nil, 422)
	ensure(len(b.Config) == 0 && b.Pass == "", 400, "provision credentials on the server")
	if n == 0 {
		require(remoteName.MatchString(b.Name), 422)
		ensure(b.Backend == "local" || b.Backend == "alias" && q.archives.Allowed(b.Name), 400, "use local or a provisioned alias")
		for _, v := range allRecords[destination](c, kind) {
			require(!strings.EqualFold(v.Name, b.Name), 409)
		}
		d = destination{ID: c.newID(kind), Name: b.Name, Backend: b.Backend, Encrypted: true, Config: map[string]string{}, Created: now()}
	} else if b.Encrypted != nil && !*b.Encrypted {
		panic(problem(400))
	}
	c.save(d.ID, d)
	return d
}

// Restrict schedules to the common five-field UTC syntax. APScheduler numbers
// weekdays from Monday; robfig starts on Sunday. Accept names to avoid ambiguity.
func nextRun(p plan, at time.Time) (*time.Time, error) {
	f := strings.Fields(p.Cron)
	if len(f) != 5 || strings.ContainsAny(f[4], "0123456789") || f[2] != "*" && f[4] != "*" {
		return nil, problem(400)
	}
	sched, e := cron.ParseStandard(p.Cron)
	if e != nil {
		return nil, problem(400)
	}
	if !p.Enabled {
		return nil, nil
	}
	next := sched.Next(at.UTC())
	if next.IsZero() {
		return nil, problem(400)
	}
	return &next, nil
}
func (q *request) planAction(c records, n int) any {
	const kind = "schedules"
	if n == 0 && q.r.Method == "GET" {
		return allRecords[plan](c, kind)
	}
	p := plan{Days: 30, Enabled: true, Attachments: true, Created: now()}
	if n != 0 {
		p = loadRecord[plan](c, kind, n)
		if q.r.Method == "POST" {
			require(q.archives.Enabled(), 503)
			return c.enqueue(p)
		}
		require(!c.busy(), 409)
		if q.r.Method == "DELETE" {
			c.remove(n)
			return nil
		}
	}
	data := M{}
	for _, k := range []string{"name", "enabled", "cron_expr", "retention_days", "include_attachments", "remote_ids"} {
		if v := q.b.Raw[k]; v != nil {
			data[k] = v
		}
	}
	require(json.Unmarshal([]byte(encoded(data)), &p) == nil, 422)
	require(len(p.Name) > 0 && len([]rune(p.Name)) <= 128 && p.Days >= 1 && p.Days <= 3650 && len(p.Remotes) > 0 && len(p.Remotes) <= 16 && len(p.Cron) <= 64, 422)
	ensure(p.Attachments, 400, "SQLite snapshots always include attachments")
	var err error
	p.Next, err = nextRun(p, time.Now())
	check(err)
	if p.Enabled {
		require(q.archives.Enabled(), 503)
	}
	available := map[int]bool{}
	for _, d := range allRecords[destination](c, "remotes") {
		available[d.ID] = true
	}
	for _, rid := range p.Remotes {
		require(available[rid], 400)
		delete(available, rid)
	}
	if n == 0 {
		p.ID = c.newID(kind)
	}
	c.save(p.ID, p)
	return p
}
func (c records) enqueue(p plan) job {
	require(!c.busy(), 409)
	j := job{ID: c.newID("runs"), Schedule: p.ID, Name: p.Name, Started: now(), Status: "running", File: id() + ".sqlite.gz.age"}
	for _, rid := range p.Remotes {
		d := loadRecord[destination](c, "remotes", rid)
		j.Targets = append(j.Targets, jobTarget{ID: rid, Remote: rid, Name: d.Name, Status: "running", Started: j.Started})
	}
	c.save(j.ID, j)
	return j
}
