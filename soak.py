"""Exercise a disposable local server, checking both live notifications and SQLite."""

import argparse
import contextlib
import http.client
import json
import sqlite3
import statistics
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from websockets.sync.client import connect

from bench import launch


def run(seconds):
    with tempfile.TemporaryDirectory() as tmp, contextlib.ExitStack() as stack:
        call, sample = stack.enter_context(launch("G", tmp))
        headers = {"Content-Type": "application/json"}

        def request(path, body=None):
            with contextlib.closing(
                http.client.HTTPConnection("127.0.0.1", call.port, timeout=12)
            ) as c:
                c.request(
                    "GET" if body is None else "POST",
                    "/api/v1/" + path,
                    None if body is None else json.dumps(body),
                    headers,
                )
                r = c.getresponse()
                assert r.status == 200, (path, r.status)
                return json.loads(r.read())

        token = request(
            "auth/register",
            {
                "email": "test@example.org",
                "password": "temporary-only",
                "device_id": "client",
            },
        )["access_token"]
        headers["Authorization"] = "Bearer " + token
        request(
            "write/ledgers",
            {"ledger_id": "test", "ledger_name": "Test", "currency": "CNY"},
        )
        sockets = [
            stack.enter_context(
                connect(f"ws://127.0.0.1:{call.port}/ws?token={token}", proxy=None)
            )
            for _ in range(4)
        ]
        for ws in sockets:
            ws.send("ping")
            assert json.loads(ws.recv(5))["type"] == "pong"

        def write(i):
            tick = time.monotonic()
            rec = request(
                "write/ledgers/test/transactions",
                {
                    "amount": 1,
                    "tx_type": "expense",
                    "note": str(i),
                    "happened_at": "2026-01-01T12:00:00Z",
                },
            )
            return rec["new_change_id"], (time.monotonic() - tick) * 1000

        def full():
            result = request("sync/full?ledger_id=test")
            if not result["snapshot"]:
                return []
            data = json.loads(result["snapshot"]["payload"]["content"])
            assert len(data["items"]) == data["count"]
            return data["items"]

        rss = []
        durations = []
        cpu, initial = sample()
        start = time.monotonic()
        n = reads = frames = 0
        last = 0
        with ThreadPoolExecutor(8) as pool:
            while time.monotonic() - start < seconds:
                begin = time.monotonic()
                writes = [pool.submit(write, n + i) for i in range(2)]
                stats = [
                    pool.submit(request, "read/ledgers/test/stats") for _ in range(4)
                ]
                snapshots = [pool.submit(full) for _ in range(2)] if n % 20 == 0 else []
                for task in stats:
                    assert n <= task.result()["transaction_count"] <= n + 2
                for task in snapshots:
                    assert n <= len(task.result()) <= n + 2
                reads += len(stats) + len(snapshots)
                cursors = []
                for task in writes:
                    cursor, ms = task.result()
                    cursors.append(cursor)
                    durations.append(ms)
                n += 2
                for ws in sockets:
                    cursor = last
                    while cursor < max(cursors):
                        frame = json.loads(ws.recv(5))
                        assert (
                            frame["type"] == "sync_change"
                            and frame["ledgerId"] == "test"
                            and frame["serverCursor"] > cursor
                        )
                        cursor = frame["serverCursor"]
                        frames += 1
                last = max(cursors)
                if n % 20 == 0 or n == 2:
                    rss.append(sample()[1])
                    if n % 120 == 0:
                        print("progress", n, round(rss[-1], 2), flush=True)
                time.sleep(max(0, 0.5 - (time.monotonic() - begin)))
        rows = full()
        assert len(rows) == n and {r["note"] for r in rows} == {
            str(i) for i in range(n)
        }
        assert all(r["amount"] == 1 for r in rows)
        end, final = sample()
        stack.close()
        with contextlib.closing(
            sqlite3.connect(
                (Path(tmp) / "beecount.sqlite").as_uri() + "?mode=ro", uri=True
            )
        ) as db:
            assert db.execute("pragma integrity_check").fetchall() == [("ok",)]
            assert not db.execute("pragma foreign_key_check").fetchone()
            assert db.execute(
                "select count(*),sum(amount) from read_tx_projection"
            ).fetchone() == (n, n)
        print(
            json.dumps(
                {
                    "writes": n,
                    "reads": reads + 1,
                    "ws_frames": frames,
                    "elapsed_s": round(time.monotonic() - start, 1),
                    "write_p95_ms": round(
                        statistics.quantiles(durations, n=100)[94], 2
                    ),
                    "cpu_s": round(end - cpu, 2),
                    "initial_mib": initial,
                    "peak_mib": max(initial, final, *rss),
                    "last_mib": final,
                    "last_minute_median_mib": statistics.median(rss[-12:]),
                    "checks": "passed",
                }
            )
        )


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--seconds", type=int, default=300)
    args = parser.parse_args()
    if not 1 <= args.seconds <= 3600:
        parser.error("duration must be between 1 and 3600 seconds")
    run(args.seconds)
