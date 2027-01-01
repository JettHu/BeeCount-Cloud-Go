import contextlib
import http.client
import json
import os
import socket
import statistics
import subprocess as sp
import sys
import tempfile
import time
from pathlib import Path

from test_paths import official, root


@contextlib.contextmanager
def launch(
    which,
    directory=None,
    *,
    rate_upstream="",
    command=None,
    admin_password=None,
    backup_fixture=False,
    ai_base="",
    docs_key=None,
    mcp_fixture=False,
):
    with (
        tempfile.TemporaryDirectory()
        if directory is None
        else contextlib.nullcontext(directory)
    ) as tmp:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        targets = {
            "G": [root / "trial"],
            "P": [sys.executable, "-I", root / "official_server.py", official],
        }
        if which == "P" and not (official / "src/main.py").is_file():
            raise RuntimeError("set BC_OFFICIAL_ROOT to a BeeCount-Cloud checkout")
        if which == "G" and admin_password:
            if directory is not None:
                raise ValueError("admin fixture requires disposable directory")
            sp.run(
                [root / "trial", "init-admin", tmp, "bootstrap@example.org"],
                input=admin_password.encode(),
                check=True,
            )
        opts = {}
        if which == "P" and os.environ.get("CI") == "true":
            opts["BC_QUIET_FIXTURES"] = "1"
        if mcp_fixture and which == "P":
            opts["TEST_MCP_LIFESPAN"] = "1"
        if ai_base:
            if directory is not None or not ai_base.startswith("http://127.0.0.1:"):
                raise ValueError(
                    "AI fixture requires disposable local storage and loopback"
                )
            opts.update(BC_AI_ENABLED="1", BC_AI_BASE_URLS=ai_base)
        if docs_key is not None:
            if not ai_base:
                raise ValueError("docs tests require loopback AI")
            opts.update(
                BC_RAG_ENABLED="1",
                RAG_INDEX_SOURCE_URL=ai_base + "/docs",
                EMBEDDING_BASE_URL=ai_base,
                EMBEDDING_MODEL="fixture",
                EMBEDDING_API_KEY=docs_key,
            )
        if backup_fixture:
            if directory is not None:
                raise ValueError("backup fixture needs an isolated working directory")
            with open(os.path.join(tmp, "fixture.pub"), "w") as key:
                key.write(
                    "age1yxdtrf084v3d3cyshztlsavn4xrwr2k9jklpjl69255mtj6vxgcsgdjt73\n"
                )
            opts.update(
                BC_BACKUP_RECIPIENT=os.path.join(tmp, "fixture.pub"),
                BC_BACKUP_STORE=os.path.join(tmp, "archives"),
            )
        started = time.perf_counter()
        p = sp.Popen(
            command or targets[which],
            cwd=tmp,
            env=dict(
                **opts,
                PATH=os.environ["PATH"],
                HOME=str(tmp),
                DATABASE_URL="sqlite:///" + str(tmp) + "/official.sqlite",
                ATTACHMENT_STORAGE_DIR=str(tmp) + "/attachments",
                BACKUP_STORAGE_DIR=str(tmp) + "/backups",
                REGISTRATION_ENABLED="true",
                EXCHANGE_RATE_UPSTREAM=rate_upstream,
                EXCHANGE_RATE_PROXY_ENABLED="true" if rate_upstream else "false",
                BOOTSTRAP_ADMIN_EMAIL="bootstrap@example.org",
                BOOTSTRAP_ADMIN_PASSWORD=admin_password or os.urandom(24).hex(),
                DATA_DIR=tmp,
                PORT=str(port),
                TEST_LOOPBACK="1",
                BC_ALLOW_REGISTRATION="1",
                JWT_SECRET=os.urandom(48).hex(),
            ),
            stdout=sp.DEVNULL,
        )
        c = http.client.HTTPConnection("127.0.0.1", port, timeout=8)
        try:
            while time.perf_counter() - started < 30:
                assert not p or p.poll() is None
                try:
                    socket.create_connection(("127.0.0.1", port), 0.1).close()
                    break
                except OSError:
                    time.sleep(0.005)
            else:
                raise TimeoutError("loopback server did not start")
            ready_ms = round((time.perf_counter() - started) * 1000, 2)
            time.sleep(0.5)

            def call(m, url, b, h):
                c.request(
                    m,
                    url,
                    b
                    if isinstance(b, bytes)
                    else json.dumps(b)
                    if b is not None
                    else None,
                    h,
                )
                r = c.getresponse()
                if os.environ.get("BC_ROUTE_TRACE"):
                    from coverage_matrix import record

                    record(which, m, url, r.status)
                return r.status, r.read()

            def sample():
                if sys.platform.startswith("linux"):
                    # ps time truncates to whole seconds on Linux.
                    proc = Path("/proc") / str(p.pid)
                    fields = (proc / "stat").read_text().rsplit(")", 1)[1].split()
                    ticks = int(fields[11]) + int(fields[12])
                    resident = int((proc / "statm").read_text().split()[1])
                    return ticks / os.sysconf("SC_CLK_TCK"), round(
                        resident * os.sysconf("SC_PAGE_SIZE") / 2**20, 2
                    )
                cpu, rss = sp.check_output(
                    ["ps", "-p", str(p.pid), "-o", "time=,rss="]
                ).split()
                return round(
                    sum(
                        float(v) * 60**i
                        for i, v in enumerate(reversed(cpu.split(b":")))
                    ),
                    3,
                ), round(int(rss) / 1024, 2)

            call.ready_ms = ready_ms
            call.port = port
            yield call, sample
        finally:
            c.close()
            if p:
                p.terminate()
                p.wait(12)


def run(which, count, *, command=None):
    with launch(which, command=command) as (call, sample):

        def api(url, b=None, auth=None, method=None, expect=True):
            h = {"Content-Type": "application/json"}
            if auth:
                h.update(
                    {
                        "Authorization": "Bearer " + auth["access_token"],
                        "X-Device-ID": auth["device_id"],
                    }
                )
            status, raw = call(
                method or ("POST" if b is not None else "GET"), "/api/v1" + url, b, h
            )
            try:
                d = json.loads(raw)
            except json.JSONDecodeError:
                d = {}
            if expect and not 200 <= status < 300:
                raise ValueError(status, raw[:140])
            return d

        def reg(i):
            return api(
                "/auth/register",
                {
                    "email": i + "@example.com",
                    "password": "trial-Testing-130!",
                    "device_name": i,
                    "platform": "web",
                    "client_type": "web",
                    "device_id": "device-" + i,
                },
            )

        initial = sample()
        a = reg("owner")
        d = api(
            "/write/ledgers",
            {"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"},
            a,
        )
        before = sample()
        samples = []
        lat = []
        for i in range(count):
            start = time.perf_counter()
            d = api(
                "/write/ledgers/family/transactions",
                {
                    "base_change_id": d["new_change_id"],
                    "tx_type": "expense",
                    "amount": 12.34,
                    "happened_at": "2026-01-02T03:04:05Z",
                    "note": "test" + str(i),
                },
                a,
            )
            lat.append((time.perf_counter() - start) * 1000)
            if i % 50 == 49:
                samples.append(sample())
        timer = time.perf_counter()
        snap = api("/sync/full?ledger_id=family", auth=a)
        assert len(json.loads(snap["snapshot"]["payload"]["content"])["items"]) == count
        restore_ms = round((time.perf_counter() - timer) * 1000, 2)
        after = sample()
        time.sleep(2)
        end = sample()
        items = json.loads(snap["snapshot"]["payload"]["content"])["items"]
        assert {i["note"] for i in items} == {"test" + str(i) for i in range(count)}
        assert all(float(i["amount"]) == 12.34 for i in items)
        assert all(i["createdByUserId"] == a["user"]["id"] for i in items)
        print(
            json.dumps(
                {
                    "target": which,
                    "count": count,
                    "listen_ms": call.ready_ms,
                    "idle_mib": initial[1],
                    "sampled_peak_mib": max(
                        x[1] for x in [initial, before, *samples, after, end]
                    ),
                    "after_2s_mib": end[1],
                    "cpu_s": round(after[0] - before[0], 3),
                    "write_p95_ms": round(statistics.quantiles(lat, n=100)[94], 2),
                    "full_ms": restore_ms,
                }
            ),
            flush=True,
        )
        return


if __name__ == "__main__":
    count = int(sys.argv[1])
    for i in range(int(sys.argv[2])):
        versions = sys.argv[3]
        j = i % len(versions)
        for v in versions[j:] + versions[:j]:
            run(v, count)
