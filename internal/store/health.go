package store

type Failure struct {
	Direction string `json:"direction"`
	Count     int64  `json:"count"`
	Reason    string `json:"reason"`
	First     string `json:"first_failed_at"`
	Last      string `json:"last_failed_at"`
}
type DeviceHealth struct {
	ID       string    `json:"device_id"`
	Name     string    `json:"device_name"`
	Failures []Failure `json:"failures"`
}

func (t *Tx) Health(user, device string) (DeviceHealth, error) {
	h := DeviceHealth{ID: device, Failures: []Failure{}}
	if e := t.QueryRow("SELECT name FROM devices WHERE id=? AND user_id=? AND revoked_at IS NULL", device, user).Scan(&h.Name); e != nil {
		return h, e
	}
	rows, e := t.Query("SELECT direction,failure_count,reason,first_failed_at,last_failed_at FROM device_sync_failures WHERE device_id=? ORDER BY direction", device)
	if e != nil {
		return h, e
	}
	defer rows.Close()
	for rows.Next() {
		var f Failure
		if e = rows.Scan(&f.Direction, &f.Count, &f.Reason, &f.First, &f.Last); e != nil {
			return h, e
		}
		h.Failures = append(h.Failures, f)
	}
	return h, rows.Err()
}
func (t *Tx) RecoverSync(device, direction string) error {
	_, e := t.Exec("DELETE FROM device_sync_failures WHERE device_id=? AND direction=?", device, direction)
	return e
}
func (t *Tx) FailSync(user, device, direction, reason, incident, stamp string) error {
	_, e := t.Exec(`INSERT INTO device_sync_failures(device_id,direction,incident_id,failure_count,reason,first_failed_at,last_failed_at)
 SELECT id,?,?,1,?,?,? FROM devices WHERE id=? AND user_id=? AND revoked_at IS NULL
 ON CONFLICT(device_id,direction) DO UPDATE SET failure_count=failure_count+1,reason=excluded.reason,last_failed_at=excluded.last_failed_at`, direction, incident, reason, stamp, stamp, device, user)
	if e != nil {
		return e
	}
	_, e = t.Exec(`INSERT INTO audit_logs(user_id,action,metadata_json)
 SELECT ?, 'sync_error',json_object('direction',direction,'reason',reason,'count',failure_count)
 FROM device_sync_failures WHERE device_id=? AND direction=? AND incident_id=? AND EXISTS(SELECT 1 FROM devices WHERE id=? AND user_id=?)`, user, device, direction, incident, device, user)
	return e
}
