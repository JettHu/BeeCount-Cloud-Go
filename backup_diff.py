"""Local HTTP backup contract. No external storage, real credentials or live data."""

import hashlib
import json
import secrets
import time
from bench import launch
from admin_diff import fields
from coverage_matrix import patterns


def run(target):
    password = secrets.token_hex(18)
    seen = {}
    with launch(target, admin_password=password, backup_fixture=True) as (call, _):
        h = {"Content-Type": "application/json"}

        def api(method, path, data=None, status=200, content=None):
            headers = h.copy()
            if content:
                headers["Content-Type"] = content
            code, raw = call(method, "/api/v1/" + path, data, headers)
            assert code == status, (target, path, code, status, raw[:200])
            if code < 300 and path.startswith("admin/"):
                full = method + " /api/v1/" + path.split("?")[0]
                key = next(k for k, p in patterns.items() if p.fullmatch(full))
                seen.setdefault(key, set())
            if path.endswith("rclone-config"):
                return raw.decode()
            obj = json.loads(raw) if raw else None
            if code < 300 and path.startswith("admin/"):
                seen[key].update(fields(obj))
            return obj

        def login(user, device, register=False, client="web"):
            cred = dict(
                email=user + "@example.org",
                device_id=device,
                password=password,
                client_type=client,
            )
            route = "auth/register" if register else "auth/login"
            h["Authorization"] = "Bearer " + api("POST", route, cred)["access_token"]

        login("bootstrap", "desktop")
        owner = h.copy()
        book = dict(ledger_id="family")
        item = dict(
            syncId="T", type="expense", amount=12, happenedAt="2025-01-01T00:00:00Z"
        )
        body = dict(ledgerSyncId="family", ledgerName="Family", items=[item], count=1)
        change = dict(
            **book,
            entity_type="ledger_snapshot",
            entity_sync_id="family",
            action="upsert",
            updated_at="2025-01-01T00:00:00Z",
            payload=dict(content=json.dumps(body)),
        )
        login("bootstrap", "phone", client="app")
        api("POST", "sync/push", dict(device_id="phone", changes=[change]))
        prefix = "admin/backups/"
        api("POST", prefix + "create", book, 403)
        h.update(owner)
        created = api("POST", prefix + "create", book)
        assert created["ledger_id"] == "family"
        api(
            "POST",
            prefix + "upload-snapshot",
            dict(**book, payload=dict(content="bad")),
            400,
        )
        saved = api(
            "POST",
            prefix + "upload-snapshot",
            dict(**book, payload=body, note="sample"),
        )
        assert saved["snapshot_id"] and saved["note"] == "sample"
        data = (
            b'--b\r\nContent-Disposition: form-data; name="ledger_id"\r\n\r\nfamily\r\n'
            b'--b\r\nContent-Disposition: form-data; name="file"; filename="copy.sqlite"\r\n'
            b"Content-Type: application/octet-stream\r\n\r\nfixture\r\n--b--\r\n"
        )
        db = api(
            "POST",
            prefix + "upload-db",
            data,
            content="multipart/form-data; boundary=b",
        )
        assert (
            db["checksum"] == hashlib.sha256(b"fixture").hexdigest()
            and db["snapshot_id"] is None
        )
        assert [
            x["kind"] for x in api("GET", prefix + "artifacts?ledger_id=family")
        ] == ["db", "snapshot"]
        api("GET", prefix + "artifacts?limit=0", status=422)
        restore = dict(snapshot_id=saved["snapshot_id"])
        login("other", "other", True)
        login("other", "web")
        api("POST", prefix + "restore", restore, 404)
        api("GET", "admin/backup/remotes", status=403)
        h.update(owner)
        result = api("POST", prefix + "restore", restore)
        assert (
            result["restored"]
            and result["change_id"] > 0
            and result["ledger_id"] == "family"
        )
        root = "admin/backup/"

        def req(method, path, data=None, status=200):
            return api(method, root + path, data, status)

        def get(path):
            return req("GET", path)

        def wait(fn):
            for _ in range(150):
                if result := fn():
                    return result
                time.sleep(0.2)
            raise AssertionError("backup timeout")

        remote = dict(name="fixture", backend_type="local", config={})
        assert get("remotes") == []
        r = req("POST", "remotes", remote, 201)
        rid = r["id"]
        rp = f"remotes/{rid}"
        req("POST", "remotes", remote, 409)
        assert get(rp + "/reveal")["name"] == "fixture"
        assert req("PATCH", rp, dict(config={}))["id"] == rid
        assert req("POST", rp + "/test")["ok"]
        assert "[fixture]" in get("rclone-config")
        assert get("remotes")[0]["last_test_ok"]
        sch = dict(
            name="Nightly", remote_ids=[rid], cron_expr="0 3 * * *", enabled=False
        )
        req("POST", "schedules", {**sch, "cron_expr": "bad"}, 400)
        sid = req("POST", "schedules", sch, 201)["id"]
        sp = f"schedules/{sid}"
        req("DELETE", rp, status=409)
        assert req("PATCH", sp, dict(retention_days=15))["retention_days"] == 15
        assert get("schedules")[0]["remote_ids"] == [rid]
        assert req("POST", sp + "/run-now", status=202)["status"] == "running"

        def finished():
            values = get("runs")["items"]
            return values and values[0]["status"] != "running" and values[0]

        job = wait(finished)
        assert job["status"] == "succeeded", (
            target,
            job.get("error_message"),
            job["targets"],
        )
        jid = job["id"]
        assert get(f"runs/{jid}")["bytes_total"] > 0
        req("POST", f"runs/{jid}/prepare-restore", status=202)
        path = f"restores/{jid}"

        def prepared():
            row = get(path)
            return row["phase"] in ("done", "failed") and row

        row = wait(prepared)
        assert row["phase"] == "done", row
        assert get("restores")["items"][0]["run_id"] == jid
        req("DELETE", path, status=204)
        req("GET", path, status=404)
        req("DELETE", sp, status=204)
        spare = req("POST", "remotes", {**remote, "name": "unused"}, 201)
        req("DELETE", f"remotes/{spare['id']}", status=204)
        if target == "G":
            req("DELETE", rp, status=409)
    return seen


if __name__ == "__main__":
    expected = run("P")
    actual = run("G")
    assert len(expected) == 23
    for route, keys in expected.items():
        assert not keys - actual[route], (route, keys - actual[route])
    print("Backup contract passed", len(expected))
