"""Run inside a disposable systemd test machine against an empty instance only."""

import http.client
import json
import os
import secrets
import sqlite3
import subprocess
import sys
import time
from contextlib import closing
from pathlib import Path

if os.environ.get("BC_DISPOSABLE") != "YES" or not __debug__:
    raise SystemExit("Requires a disposable test installation")
duration = int(sys.argv[1])
if duration < 1:
    raise SystemExit("duration must be positive")
with closing(
    sqlite3.connect("file:/var/lib/beecount-go/beecount.sqlite?mode=ro", uri=True)
) as db:
    if db.execute("select 1 from users limit 1").fetchone():
        raise SystemExit("Refusing to run on initialized installation")
cred = dict(
    email="soak@example.org", password=secrets.token_urlsafe(32), device_id="soak"
)
os.umask(0o077)


def control(*args):
    return subprocess.check_output(["systemctl", *args], text=True).strip()


def call(path, body=None):
    c = http.client.HTTPConnection("127.0.0.1", 18080, timeout=8)
    try:
        c.request(
            "GET" if body is None else "POST",
            "/api/v1/" + path,
            json.dumps(body) if body is not None else None,
            headers,
        )
        response = c.getresponse()
        assert response.status == 200, (path, response.status)
        return json.loads(response.read())
    finally:
        c.close()


headers = {"Content-Type": "application/json"}
cfg = Path("/etc/beecount-go/server.env")
old = cfg.read_text()
assert "BC_BIND=127.0.0.1" in old and "BC_ALLOW_REGISTRATION=0" in old
try:
    cfg.write_text(old.replace("BC_ALLOW_REGISTRATION=0", "BC_ALLOW_REGISTRATION=1"))
    control("restart", "beecount-go")
    call("auth/register", cred)
finally:
    cfg.write_text(old)
    control("restart", "beecount-go")
headers["Authorization"] = "Bearer " + call("auth/login", cred)["access_token"]
call("write/ledgers", dict(ledger_id="soak", ledger_name="Soak", currency="CNY"))
pid = control("show", "beecount-go", "-p", "MainPID", "--value")
start = time.monotonic()
n = count = 0
samples = []
while time.monotonic() - start < duration:
    if n % 20 == 0:
        call(
            "write/ledgers/soak/transactions",
            dict(
                amount=1,
                tx_type="expense",
                happened_at="2026-01-01T00:00:00Z",
                note=str(count),
            ),
        )
        count += 1
        samples.append(
            int(Path(f"/proc/{pid}/status").read_text().split("VmRSS:")[1].split()[0])
        )
    elif n % 20 == 1:
        snap = call("sync/full?ledger_id=soak")
        assert json.loads(snap["snapshot"]["payload"]["content"])["count"] == count
    else:
        assert call("read/ledgers/soak/stats")["transaction_count"] == count
    n += 1
    time.sleep(0.05)
assert pid == control("show", "beecount-go", "-p", "MainPID", "--value")
print(
    "requests,writes,RSS KiB initial/max/final",
    n,
    count,
    samples[0],
    max(samples),
    samples[-1],
)
print(control("show", "beecount-go", "-p", "NRestarts", "-p", "CPUUsageNSec"))
