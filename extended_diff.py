"""Business invariants and direct paired checks against the official service."""

import json
import secrets
from datetime import datetime, timezone, timedelta
from bench import launch


def run(target, now):
    results = {}
    with launch(target) as (call, _):
        h = {"Content-Type": "application/json"}

        def api(name, path, data=None, method=None, expect=200, more=None):
            status, raw = call(
                method or ("GET" if data is None else "POST"),
                "/api/v1/" + path,
                data,
                h | (more or {}),
            )
            assert status == expect, (name, status, raw[:240])
            results[name] = status
            if status != 200 or not raw:
                return
            if raw == b"receipt":
                return raw
            return json.loads(raw)

        for user in ["other", "owner"]:
            a = api(
                user,
                "auth/register",
                dict(
                    email=user + "@example.org",
                    password=secrets.token_urlsafe(24),
                    device_id=user,
                ),
            )
            if user == "other":
                other = a["access_token"]
        h.update(
            {"Authorization": "Bearer " + a["access_token"], "X-Device-ID": "owner"}
        )
        for book in ["home", "dest"]:
            api(
                book,
                "write/ledgers",
                dict(ledger_id=book, ledger_name=book, currency="CNY"),
            )
        w = "write/ledgers/home/"
        r = "read/ledgers/home/"
        budget = dict(
            type="total",
            period="monthly",
            amount=100,
            start_day=1,
            enabled=True,
            base_change_id=0,
        )
        bid = api("budget", "%sbudgets" % w, budget)["entity_id"]

        def amount(name, value):
            rows = api(name, r + "budgets")
            assert len(rows) == 1 and rows[0]["amount"] == value, rows

        amount("created", 100)
        api("patch", w + "budgets/" + bid, dict(amount=150, base_change_id=0), "PATCH")
        amount("patched", 150)
        usage = r + "budgets/usage?include_recurring=true&time_zone="
        api("invalid-zone", usage + "Invalid/Zone", expect=422)

        def used(name, value):
            resp = api(name, usage + "UTC")
            assert resp["items"] == [{"budget_id": bid, "used": value}], resp
            results[name] = [
                value,
                resp["recurring_reserve"],
                resp["recurring_reserve_items"],
            ]

        used("empty", 0)
        due = now + timedelta(minutes=15)
        rule = dict(
            name="rent",
            transaction=dict(amount=20, tx_type="expense"),
            frequency="monthly",
            time_zone="UTC",
            starts_at=due.isoformat(),
        )
        api(
            "rule",
            "ledgers/home/recurring-rules",
            dict(
                action="create",
                confirm=True,
                client_id="00000000-0000-4000-8000-000000000018",
                data=rule,
            ),
        )
        used("reserve", 0)
        expected = 20 if due.month == now.month else 0
        assert results["reserve"][1] == expected, results["reserve"]
        payload = b'--fixture\r\nContent-Disposition: form-data; name="ledger_id"\r\n\r\nhome\r\n--fixture\r\nContent-Disposition: form-data; name="file"; filename="receipt.txt"\r\nContent-Type: text/plain\r\n\r\nreceipt\r\n--fixture--\r\n'
        file = api(
            "upload",
            "attachments/upload",
            payload,
            more={"Content-Type": "multipart/form-data; boundary=fixture"},
        )["file_id"]
        assert api("download", "attachments/" + file) == b"receipt"
        api(
            "private",
            "attachments/" + file,
            expect=403 if target == "P" else 404,
            more={"Authorization": "Bearer " + other, "X-Device-ID": "other"},
        )
        results["private"] = "denied"
        tx = dict(
            base_change_id=0,
            tx_type="expense",
            amount=12.5,
            happened_at=now.isoformat(),
        )
        api("excluded", w + "transactions", tx | {"exclude_from_budget": True})
        used("exclude-check", 0)
        item = api(
            "write", w + "transactions", tx | {"attachments": [{"cloudFileId": file}]}
        )
        used("spent", 12.5)
        entry = dict(sync_id=item["entity_id"], revision=item["new_change_id"])

        def move(name, items, expected=200):
            return api(
                name,
                w + "transactions/batch/move",
                dict(target_ledger_id="dest", items=items),
                expect=expected,
                more={
                    "Idempotency-Key": "00000000-0000-4000-8000-0000000000"
                    + ("20" if expected == 200 else "21")
                },
            )

        move("rollback", [entry, dict(sync_id="missing", revision=2)], 409)
        used("unchanged", 12.5)
        result = move("move", [entry])
        assert move("replay", [entry]) == result
        assert (
            api("copy", "attachments/" + result["attachment_ids"][file]) == b"receipt"
        )
        used("after-move", 0)
        assert api("destination", "read/ledgers/dest/stats")["transaction_count"] == 1
        api("delete", w + "budgets/" + bid, dict(base_change_id=0), method="DELETE")
        assert api("deleted", r + "budgets") == []
    return results


if __name__ == "__main__":
    now = datetime.now(timezone.utc).replace(microsecond=0)
    p = run("P", now)
    g = run("G", now)
    assert g == p, {k: (p[k], g[k]) for k in p if p[k] != g[k]}
    print(len(p), "paired budget, attachment and move checks passed")
