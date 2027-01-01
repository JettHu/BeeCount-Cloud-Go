"""Populate disposable SQLite history, then measure real HTTP reads and verify recovery."""

import http.client
from concurrent.futures import ThreadPoolExecutor
import json
import os
import sqlite3
import tempfile
import threading
import time
from contextlib import closing
from pathlib import Path

from bench import launch


def verify(data, n):
    snap = json.loads(data["snapshot"]["payload"]["content"])
    assert len(snap["items"]) == snap["count"] == n
    assert {i["syncId"] for i in snap["items"]} == {
        "t" + str(i) for i in range(1, n + 1)
    }
    assert sum(i["amount"] for i in snap["items"]) == 12.5 * n


def run(n):
    with tempfile.TemporaryDirectory() as tmp, launch("G", Path(tmp)) as (call, sample):
        headers = {"Content-Type": "application/json"}

        def request(path, body=None):
            code, raw = call(
                "POST" if body else "GET", "/api/v1/" + path, body, headers
            )
            assert code == 200, (path, code)
            return raw

        a = json.loads(
            request(
                "auth/register",
                dict(
                    email="local@example.org",
                    password="temporary-only",
                    device_id="history",
                ),
            )
        )
        headers.update(Authorization="Bearer " + a["access_token"])
        request(
            "write/ledgers",
            dict(ledger_id="book", ledger_name="History", currency="CNY"),
        )
        db = Path(tmp) / "beecount.sqlite"
        with closing(sqlite3.connect(db)) as conn, conn:
            conn.execute(
                """WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<?)
        INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at,updated_by_device_id,updated_by_user_id)
        SELECT user_id,id,'transaction','t'||i,'upsert',
        json_object('type','expense','amount',12.5,'happenedAt',strftime('%Y-%m-%dT%H:%M:%SZ','2015-01-01','+'||i||' hours'),'note','午餐'||i),
        '2026-01-01T00:00:00Z','history',user_id FROM seq CROSS JOIN ledgers""",
                (n,),
            )
            conn.execute("""INSERT INTO read_tx_projection(ledger_id,sync_id,user_id,tx_type,amount,happened_at,note,created_by_user_id,source_change_id)
        SELECT ledger_id,entity_sync_id,user_id,'expense',12.5,json_extract(payload_json,'$.happenedAt'),json_extract(payload_json,'$.note'),user_id,change_id FROM sync_changes WHERE entity_type='transaction'""")
        print(n, "db MiB", round(db.stat().st_size / 2**20, 2), flush=True)
        for path in [
            "read/workspace/analytics?scope=month&period=2015-01",
            "read/workspace/net-worth-history",
            "read/ledgers/book/stats",
            "sync/pull?since=1&limit=1000",
            "sync/full?ledger_id=book",
        ]:
            stop = threading.Event()
            cpu, rss = sample()
            samples = [rss]

            def watch():
                while not stop.wait(0.02):
                    samples.append(sample()[1])

            t = threading.Thread(target=watch)
            t.start()
            try:
                start = time.monotonic()
                raw = request(path)
                elapsed = time.monotonic() - start
            finally:
                stop.set()
                t.join()
            end, after = sample()
            data = json.loads(raw)
            if path.startswith("sync/full"):
                verify(data, n)
            elif path.startswith("sync/pull"):
                assert len(data["changes"]) == 1000 and data["has_more"]
            elif "analytics" in path:
                assert data["summary"]["transaction_count"] == 743
            elif "net-worth" in path:
                assert len(data["series"]) >= 12
            else:
                assert data["transaction_count"] == n
            print(
                n,
                path,
                "seconds,cpu,RSS,peak,after,response MiB",
                round(elapsed, 3),
                round(end - cpu, 3),
                rss,
                max(*samples, after),
                after,
                round(len(raw) / 2**20, 3),
                flush=True,
            )

        if n == 100000 and not os.getenv("BC_SHORT"):
            del data, raw
            ready = threading.Barrier(4, timeout=10)

            def fetch():
                with closing(
                    http.client.HTTPConnection("127.0.0.1", call.port, timeout=30)
                ) as c:
                    ready.wait()
                    c.request(
                        "GET", "/api/v1/sync/full?ledger_id=book", headers=headers
                    )
                    r = c.getresponse()
                    assert r.status == 200, r.status
                    return r.read()

            with ThreadPoolExecutor(4) as pool:
                cpu, rss = sample()
                samples = [rss]
                start = time.monotonic()
                futures = [pool.submit(fetch) for _ in range(4)]
                while not all(f.done() for f in futures):
                    samples.append(sample()[1])
                    time.sleep(0.02)
                elapsed = time.monotonic() - start
                end, after = sample()
                for f in futures:
                    verify(json.loads(f.result()), n)
                print(
                    n,
                    "4 simultaneous full restores seconds,cpu,peak MiB",
                    round(elapsed, 3),
                    round(end - cpu, 3),
                    max(*samples, after),
                )


if __name__ == "__main__":
    for n in [100000] * 3 if os.getenv("BC_SHORT") else [10000, 100000]:
        run(n)
