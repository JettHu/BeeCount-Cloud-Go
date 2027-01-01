"""Mixed local load. No external destination, credentials or existing DB."""

import concurrent.futures as cf
import contextlib, json, http.client, os, pathlib, socket, statistics, subprocess, sys, tempfile, time
from websockets.sync.client import connect


def run(binary):
    with (
        tempfile.TemporaryDirectory() as tmp,
        socket.socket() as sock,
        contextlib.ExitStack() as stack,
    ):
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
        sock.close()
        p = subprocess.Popen(
            [str(pathlib.Path(binary).resolve())],
            env=dict(
                os.environ,
                PORT=str(port),
                DATA_DIR=tmp,
                JWT_SECRET=os.urandom(48).hex(),
                TEST_LOOPBACK="1",
                BC_ALLOW_REGISTRATION="1",
            ),
        )

        def stop():
            p.terminate()
            try:
                p.wait(10)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait()
                raise

        stack.callback(stop)

        def sample():
            cpu, rss = subprocess.check_output(
                ["ps", "-p", str(p.pid), "-o", "time=,rss="]
            ).split()
            return sum(
                float(x) * 60**i for i, x in enumerate(reversed(cpu.split(b":")))
            ), int(rss) / 1024

        for _ in range(100):
            try:
                socket.create_connection(("127.0.0.1", port), 0.2).close()
                break
            except OSError:
                time.sleep(0.03)

        def client():
            return http.client.HTTPConnection("127.0.0.1", port, timeout=12)

        h = {"Content-Type": "application/json"}

        def api(c, path, b=None):
            c.request(
                "GET" if b is None else "POST",
                "/api/v1/" + path,
                json.dumps(b) if b != None else None,
                h,
            )
            r = c.getresponse()
            body = r.read()
            assert r.status == 200, (path, r.status)
            return json.loads(body)

        c = client()
        token = api(
            c,
            "auth/register",
            dict(email="load@example.org", password="test-password", device_id="phone"),
        )["access_token"]
        h["Authorization"] = "Bearer " + token
        api(
            c,
            "write/ledgers",
            dict(ledger_id="home", ledger_name="Home", currency="CNY"),
        )
        for _ in range(10):
            ws = stack.enter_context(
                connect(
                    f"ws://127.0.0.1:{port}/ws?token={token}",
                    max_queue=None,
                    proxy=None,
                )
            )
            ws.send("ping")
            assert json.loads(ws.recv(3))["type"] == "pong"
        idle, base = sample()
        time.sleep(2)
        start, _ = sample()

        def worker(i):
            with contextlib.closing(client()) as conn:
                times = []
                for j in range(50):
                    tick = time.perf_counter()
                    if i < 2:
                        api(
                            conn,
                            "write/ledgers/home/transactions",
                            dict(
                                amount=1,
                                tx_type="expense",
                                happened_at="2026-01-02T00:00:00Z",
                                note=f"{i}-{j}",
                            ),
                        )
                    else:
                        api(
                            conn,
                            "sync/full?ledger_id=home"
                            if i < 4
                            else "read/ledgers/home/stats",
                        )
                    times.append((time.perf_counter() - tick) * 1000)
                return times

        with cf.ThreadPoolExecutor(8) as pool:
            tasks = [pool.submit(worker, i) for i in range(8)]
            peak = base
            while not all(t.done() for t in tasks):
                peak = max(peak, sample()[1])
                time.sleep(0.04)
            times = [t.result() for t in tasks]
        cpu, rss = sample()
        assert api(c, "read/ledgers/home/stats")["transaction_count"] == 100
        c.close()

        def p95(groups):
            return round(statistics.quantiles(sum(groups, []), n=100)[94], 2)

        print(
            binary,
            "idle_cpu_s,ws_rss_MiB,max_sample_MiB,cpu_s,write_p95_ms,read_p95_ms",
            [
                round(start - idle, 2),
                round(base, 2),
                round(max(peak, rss), 2),
                round(cpu - start, 2),
                p95(times[:2]),
                p95(times[2:]),
            ],
            flush=True,
        )


if __name__ == "__main__":
    for i in range(3):
        for binary in sys.argv[1:][:: 1 if i % 2 == 0 else -1]:
            run(binary)
