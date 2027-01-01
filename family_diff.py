"""Direct contract checks for ownership and member access on official and Go servers."""

import json

from bench import launch


def run(target):
    trace = []
    with launch(target) as (call, _):

        def api(path, auth=None, body=None, method=None, expected=200):
            headers = {"Content-Type": "application/json"}
            if auth:
                headers.update(
                    {
                        "Authorization": "Bearer " + auth["access_token"],
                        "X-Device-ID": auth["device_id"],
                    }
                )
            code, raw = call(
                method or ("GET" if body is None else "POST"),
                "/api/v1/" + path,
                body,
                headers,
            )
            assert code == expected, (path, code, expected)
            trace.append(code)
            return json.loads(raw) if raw else None

        a, b = [
            api(
                "auth/register",
                body={
                    "email": n + "@example.org",
                    "password": "example-password",
                    "device_id": "phone-" + n,
                    "platform": "ios",
                    "device_name": "phone",
                },
            )
            for n in ("alpha", "beta")
        ]
        for account in (a, b):
            dev = api("devices", account)
            assert len(dev) == 1 and dev[0]["id"] == account["device_id"]
            trace.append(dev[0]["platform"])
            assert not api("auth/2fa/status", account)["enabled"]
        api(
            "write/ledgers",
            a,
            {"ledger_id": "book", "ledger_name": "Family", "currency": "CNY"},
        )
        base = "ledgers/book/"
        change = base + "transfer"
        to_a = {"new_owner_user_id": a["user"]["id"]}
        to_b = {"new_owner_user_id": b["user"]["id"]}
        api(change, a, to_a, expected=409)
        api(change, a, to_b, expected=404)
        inv = api(base + "invites", a, {"role": "editor"}, expected=201)
        api("invites/" + inv["code"] + "/accept", b, {})
        api(change, b, to_a, expected=404)
        # Membership must not grant access to another user's global overrides.
        write = "write/exchange-rate-overrides"
        read = "read/exchange-rate-overrides"
        pair = {"base_currency": "USD", "quote_currency": "EUR"}
        remove = write + "?base_currency=USD&quote_currency=EUR"
        owner = api(write, a, dict(**pair, rate="1.20"), method="PUT")
        assert api(read, b) == []
        api(remove, b, method="DELETE", expected=404)
        editor = api(write, b, dict(**pair, rate="1.15"), method="PUT")
        assert owner["sync_id"] != editor["sync_id"]
        for current, other, request in [(a, b, to_b), (b, a, to_a)]:
            result = api(change, current, request)
            for rows in (result, api(base + "members", other)):
                roles = {x["email"]: x["role"] for x in rows}
                assert len(rows) == 2 and sorted(roles.values()) == ["editor", "owner"]
                assert roles[other["user"]["email"]] == "owner"
                trace.append(roles)
            for who, expected in [(a, owner), (b, editor)]:
                rows = api(read, who)
                assert (
                    len(rows) == 1 and rows[0].pop("updated_at") and rows[0] == expected
                )
                feed = api("sync/pull?since=0", who)
                rates = [
                    c
                    for c in feed["changes"]
                    if c["entity_type"] == "exchange_rate_override"
                ]
                assert [c["entity_sync_id"] for c in rates] == [expected["sync_id"]]
                assert rates[0]["updated_by_device_id"] == who["device_id"]
        api(remove, a, method="DELETE")
        assert api(read, b)[0]["rate"] == "1.15"
        return trace


if __name__ == "__main__":
    reference = run("P")
    assert run("G") == reference
    print("Family transfer and device contract passed", len(reference))
