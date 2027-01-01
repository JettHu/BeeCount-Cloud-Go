package server

import (
	"context"
	"log"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

// A single consumer serializes scheduled and manual work. HTTP enqueues in
// SQLite before waking it. No writer lock is held during a snapshot or copy.
func (s *server) backupLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		s.processBackups(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.backupWake:
		case <-ticker.C:
		}
	}
}
func (s *server) processBackups(ctx context.Context) {
	defer func() {
		if recover() != nil {
			log.Print("backup state error; retrying at next tick")
		}
	}()
	var owner, sum string
	var j job
	var r preparation
	var key int
	aliases := map[int]string{}
	s.tx(func(t *store.Tx) {
		rows, e := t.Query("SELECT DISTINCT b.owner FROM backup_records b JOIN users u ON u.id=b.owner WHERE u.is_admin=1 AND u.is_enabled=1")
		check(e)
		defer rows.Close()
		var owners []string
		for rows.Next() {
			var u string
			check(rows.Scan(&u))
			owners = append(owners, u)
		}
		check(rows.Err())
		for _, u := range owners {
			c := records{t, u}
			for _, p := range allRecords[plan](c, "schedules") {
				if p.Enabled && p.Next != nil && !p.Next.After(time.Now()) && !c.busy() {
					p.Next, e = nextRun(p, time.Now())
					check(e)
					c.save(p.ID, p)
					c.enqueue(p)
				}
			}
			for _, run := range allRecords[job](c, "runs") {
				if run.Status == "running" {
					j = run
					owner = u
					break
				}
			}
			for _, prep := range allRecords[preparation](c, "restores") {
				if prep.Phase == "downloading" {
					r = prep
					owner = u
					key = c.prep(r.ID)
					check(t.QueryRow("SELECT checksum FROM backup_records WHERE id=? AND owner=? AND kind='runs'", r.ID, u).Scan(&sum))
					break
				}
			}
			if owner != "" {
				for _, d := range allRecords[destination](c, "remotes") {
					if d.Backend == "alias" {
						aliases[d.ID] = d.Name
					}
				}
				return
			}
		}
	})
	if owner == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if key != 0 {
		err := s.archives.StageEncrypted(ctx, r.File, aliases[r.Remote], sum)
		r.Finished = new(now())
		if err != nil {
			r.Phase = "failed"
			r.Error = new("encrypted archive unavailable or checksum mismatch")
		} else {
			r.Phase = "done"
			r.Received = r.Bytes
			r.Path = new("restore-" + r.File)
		}
		s.tx(func(t *store.Tx) { records{t, owner}.save(key, r) })
		return
	}
	var e error
	sum, j.Bytes, e = s.archives.Create(ctx, j.File)
	success := 0
	for i, v := range j.Targets {
		err := e
		if alias := aliases[v.Remote]; alias != "" && err == nil {
			err = s.archives.Copy(ctx, j.File, alias, sum)
		}
		v.Finished = new(now())
		if err == nil {
			v.Bytes = j.Bytes
			v.Status = "succeeded"
			success++
		} else {
			v.Error = new("snapshot or verified copy failed")
			v.Status = "failed"
		}
		j.Targets[i] = v
	}
	j.Finished = new(now())
	j.Status = "succeeded"
	if success == 0 {
		j.Status = "failed"
		j.Error = new("no verified target")
	} else if success < len(j.Targets) {
		j.Status = "partial"
	}
	var expired []string
	s.tx(func(t *store.Tx) {
		c := records{t, owner}
		c.save(j.ID, j)
		exec(t, "UPDATE backup_records SET checksum=? WHERE id=?", sum, j.ID)
		p := loadRecord[plan](c, "schedules", j.Schedule)
		p.Last = &j.Started
		p.Status = &j.Status
		c.save(p.ID, p)
		// Expire only local copies after a completely successful run. Remote
		// retention belongs to the operator and never deletes unrelated backups.
		if j.Status == "succeeded" {
			cutoff := time.Now().UTC().AddDate(0, 0, -p.Days)
			for _, old := range allRecords[job](c, "runs") {
				start, err := time.Parse(time.RFC3339Nano, old.Started)
				if err == nil && old.Schedule == p.ID && old.ID != j.ID && start.Before(cutoff) {
					expired = append(expired, old.File)
				}
			}
		}
	})
	for _, name := range expired {
		if e := s.archives.Remove(name, false); e != nil {
			log.Print("backup retention failed")
		}
	}
}

func (s *server) interruptBackups() error {
	_, err := s.db.Exec(`UPDATE backup_records SET body=json_set(body,
 CASE kind WHEN 'runs' THEN '$.status' ELSE '$.phase' END,'failed',
 '$.finished_at',?,'$.error_message','interrupted by restart')
 WHERE (kind='runs' AND json_extract(body,'$.status')='running')
 OR (kind='restores' AND json_extract(body,'$.phase')='downloading')`, now())
	return err
}
