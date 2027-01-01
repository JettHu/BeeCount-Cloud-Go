"""Read exactly the same ledger throughout a soak, then observe idle RSS."""

import argparse
import json
import statistics
import time
from bench import launch


def run(seconds, size, idle):
    with launch("G") as (call, sample):
        headers = {"Content-Type": "application/json"}

        def request(path, body=None):
            code, data = call(
                "GET" if body is None else "POST", "/api/v1/" + path, body, headers
            )
            if code != 200:
                raise RuntimeError((path, code))
            return json.loads(data)

        auth = request(
            "auth/register",
            dict(
                email="fixed@example.org", device_id="fixed", password="temporary-only"
            ),
        )
        headers["Authorization"] = "Bearer " + auth["access_token"]
        request(
            "write/ledgers",
            dict(ledger_id="fixed", ledger_name="Fixed", currency="CNY"),
        )
        for i in range(size):
            request(
                "write/ledgers/fixed/transactions",
                dict(
                    tx_type="expense",
                    amount=1,
                    note=str(i),
                    happened_at="2026-01-02T03:04:05Z",
                ),
            )

        def read():
            snap = request("sync/full?ledger_id=fixed")["snapshot"]["payload"][
                "content"
            ]
            return json.loads(snap)["items"]

        expected = read()
        if len(expected) != size:
            raise RuntimeError("incomplete seed")
        cpu, rss = sample()
        start = time.monotonic()
        samples = [rss]
        count = 0
        while time.monotonic() - start < seconds:
            now = time.monotonic()
            if read() != expected:
                raise RuntimeError("snapshot changed")
            count += 1
            if count % 10 == 0:
                samples.append(sample()[1])
                if count % 120 == 0:
                    print(count, samples[-1], flush=True)
            time.sleep(max(0, 0.25 - (time.monotonic() - now)))
        end, last = sample()
        elapsed = time.monotonic() - start
        time.sleep(idle)
        print(
            json.dumps(
                dict(
                    writes=size,
                    reads=count,
                    seconds=elapsed,
                    cpu_s=end - cpu,
                    initial_mib=rss,
                    peak_mib=max(*samples, last),
                    first_minute_mib=statistics.median(samples[:24]),
                    last_minute_mib=statistics.median(samples[-24:]),
                    last_mib=last,
                    idle_s=idle,
                    idle_mib=sample()[1],
                )
            )
        )


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--seconds", type=int, default=600)
    p.add_argument("--size", type=int, default=3000)
    p.add_argument("--idle", type=int, default=60)
    a = p.parse_args()
    if min(a.seconds, a.size) < 1 or a.idle < 0:
        p.error("invalid duration or size")
    run(a.seconds, a.size, a.idle)
