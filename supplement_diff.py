"""Exercise less frequent app operations without persisting user identifiers."""

import base64
import hashlib
import json

from bench import launch


def run(target):
    trace = []
    with launch(target) as (call, _):
        h = {"Content-Type": "application/json"}

        def api(path, b=None, method=None, extra=None):
            n, raw = call(
                method or ("POST" if b is not None else "GET"),
                "/api/v1/" + path,
                b,
                h | (extra or {}),
            )
            assert 200 <= n < 300, (path, n, raw[:200])
            trace.append(n)
            if raw.startswith(b"\x89PNG"):
                return raw
            if raw:
                return json.loads(raw)

        creds = dict(
            email="a@example.org",
            device_id="secondary",
            password="temporary-only",
            platform="ios",
        )
        second = api("auth/register", creds)
        user = api("auth/login", creds | {"device_id": "primary"})
        member = api(
            "auth/register", creds | {"email": "b@example.org", "device_id": "guest"}
        )

        def auth(a):
            h.update(
                Authorization="Bearer " + a["access_token"],
                **{"X-Device-ID": a["device_id"]},
            )

        for path, status in [("/healthz", "ok"), ("/ready", "ready")]:
            code, raw = call("GET", path, None, {})
            assert code == 200 and json.loads(raw) == {"status": status}
        code, raw = call("GET", "/metrics", None, {})
        assert code == 200 and b"# TYPE beecount_http_requests_total counter" in raw
        auth(user)
        health = "devices/" + second["device_id"] + "/sync-health"
        assert call("GET", "/api/v1/" + health, None, h)[0] == 403
        web = api("auth/login", creds | {"device_id": "browser", "client_type": "web"})
        auth(web)
        result = api(health)
        assert (
            result["device_id"] == second["device_id"]
            and result["failures"] == []
            and isinstance(result["device_name"], str)
        )
        assert (
            call(
                "GET",
                "/api/v1/devices/" + member["device_id"] + "/sync-health",
                None,
                h,
            )[0]
            == 404
        )
        auth(user)
        api("devices/" + second["device_id"] + "/revoke", {})
        auth(web)
        assert call("GET", "/api/v1/" + health, None, h)[0] == 404
        auth(user)
        assert (
            api("profile/me", dict(display_name="Demo"), "PATCH")["display_name"]
            == "Demo"
        )
        assert api("profile/annual-reminder", dict(action="claim", year=2025))[
            "granted"
        ]
        trace.append(api("read/exchange-rate-overrides"))
        for k in ["src", "dst"]:
            api("write/ledgers", dict(ledger_id=k, ledger_name=k, currency="CNY"))
        assert len(api("read/ledgers")) == 2
        w = "write/ledgers/src/"
        api(w + "meta", dict(ledger_name="Trip", base_change_id=0), "PATCH")
        assert api("read/ledgers/src")["ledger_name"] == "Trip"
        tx = api(
            w + "transactions",
            dict(
                tx_type="expense",
                amount=5,
                happened_at="2026-01-01T01:00:00Z",
                base_change_id=0,
            ),
        )
        auth(web)
        base = "write/ledgers/dst/"
        account = api(
            base + "accounts",
            dict(
                name="Bank",
                account_type="bank_card",
                initial_balance=1000,
                base_change_id=0,
                currency="CNY",
            ),
        )["entity_id"]
        for month, amount in [(1, 10), (2, 20), (3, 420)]:
            api(
                base + "transactions",
                dict(
                    tx_type="expense",
                    amount=amount,
                    base_change_id=0,
                    account_id=account,
                    account_name="Bank",
                    category_name="Meals",
                    happened_at=f"2026-{month:02d}-01T16:15:00Z",
                ),
            )
        for query in [
            "scope=year&period=2026",
            "scope=all&metric=balance",
            "scope=month&period=2026-01",
        ]:
            report = api(
                "read/workspace/analytics?ledger_id=dst&tz_offset_minutes=480&" + query
            )
            trace.append(report)
        history = api("read/workspace/net-worth-history?ledger_id=dst")
        assert history["series"][2]["net_worth"] == 550, history["series"][:3]
        trace.append(history)
        batch = base + "transactions/batch"
        result = api(
            batch,
            dict(
                transactions=[
                    dict(amount=i, happened_at="2026-06-05T01:02:03Z") for i in [5, 6]
                ]
            ),
        )
        ids = result["created_sync_ids"]
        assert len(ids) == len(set(ids)) == 2
        deleted = api(batch + "/delete", dict(tx_ids=ids + ids + ["missing"]))
        assert deleted["deleted_tx_ids"] == ids
        trace.append(deleted["failed"])
        auth(member)
        assert api("read/workspace/analytics?scope=all&ledger_id=dst")["series"] == []
        auth(user)
        prep = api(
            w + "transactions/batch/move/prepare",
            dict(target_ledger_id="dst", transaction_ids=[tx["entity_id"]]),
        )
        assert prep
        empty = api(
            "attachments/batch-exists", dict(ledger_id="src", sha256_list=["a" * 64])
        )
        trace.append(empty)
        png = base64.b64decode(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
        )
        body = (
            b'--pic\r\nContent-Disposition: form-data; name="file"; filename="image.png"\r\nContent-Type: image/png\r\n\r\n'
            + png
            + b"\r\n--pic--\r\n"
        )
        content = {"Content-Type": "multipart/form-data; boundary=pic"}
        assert api("profile/avatar", body, extra=content)["avatar_version"] > 0
        assert api("profile/avatar/" + user["user"]["id"]) == png
        assert (
            api("attachments/category-icons/upload", body, extra=content)["sha256"]
            == hashlib.sha256(png).hexdigest()
        )
        base = "ledgers/src/"

        def invite():
            return api(base + "invites", dict(role="editor", expires_in_hours=24))[
                "code"
            ]

        code = invite()
        assert api(base + "invites")
        api(base + "invites/" + code, method="DELETE")
        code = invite()
        auth(member)
        api("invites/" + code + "/accept", {})
        assert api(base + "shared-resources") is not None
        auth(user)
        assert (
            api(base + "members/" + member["user"]["id"], dict(role="editor"), "PATCH")[
                "role"
            ]
            == "editor"
        )
    return trace


if __name__ == "__main__":
    p = run("P")
    g = run("G")
    assert p == g, (p, g)
    print("Supplemental HTTP operations passed")
