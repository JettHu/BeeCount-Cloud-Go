"""Compare selected provider fields across the two servers with real sessions."""

from bench import launch
import json
import secrets


def run(target):
    trace = []
    with launch(target) as (call, _):
        headers = {"Content-Type": "application/json"}

        def api(path, b=None, method=None):
            n, raw = call(
                method or ("GET" if b is None else "POST"),
                "/api/v1/" + path,
                b,
                headers,
            )
            assert 200 <= n < 300, (path, n, raw[:160])
            return json.loads(raw) if raw else None

        a = api(
            "auth/register",
            dict(
                email="phone@example.org",
                password=secrets.token_urlsafe(24),
                device_id="d1",
                device_name="iPhone",
                platform="ios",
            ),
        )
        headers.update(
            {"Authorization": "Bearer " + a["access_token"], "X-Device-ID": "d1"}
        )
        api("write/ledgers", dict(ledger_id="home", ledger_name="Home", currency="CNY"))
        p = "ledgers/home/recurring-rules"
        b = dict(
            action="create",
            client_id="00000000-0000-4000-8000-000000000012",
            data=dict(
                name="rent",
                transaction=dict(amount=100, tx_type="expense"),
                frequency="monthly",
                time_zone="Asia/Shanghai",
                starts_at="2035-01-01T08:00:00+08:00",
            ),
        )
        trace.append(api(p, b))
        b["confirm"] = True
        r = api(p, b)
        trace.append([r["status"], r["revision"], r["next_occurrences"]])
        row = api(p)["items"][0]
        trace.append([row["can_edit"], row["next_local"], row["data"]["rule"]["name"]])
        for action in ["pause", "resume", "delete"]:
            r = api(
                p,
                dict(
                    action=action,
                    record_id=r["id"],
                    expected_revision=r["revision"],
                    confirm=True,
                ),
            )
            trace.append([r["revision"], r["status"]])
        assert api(p)["items"] == []
        base = "write/ledgers/home/"
        read = "read/ledgers/home/"
        for resource, body in [
            (
                "accounts",
                dict(
                    name="Bank",
                    account_type="bank_card",
                    initial_balance=100,
                    currency="CNY",
                ),
            ),
            ("categories", dict(name="Food", kind="expense")),
            ("tags", dict(name="Family", color="#112233")),
            (
                "transactions",
                dict(
                    tx_type="expense",
                    amount=12.5,
                    happened_at="2026-04-01T00:00:00Z",
                    note="lunch",
                ),
            ),
        ]:
            created = api(base + resource, dict(base_change_id=0, **body))
            key = created["entity_id"]
            route = base + resource + "/" + key
            field = "note" if resource == "transactions" else "name"
            patch = {field: "updated", "base_change_id": created["new_change_id"]}
            edited = api(route, patch, "PATCH")
            found = [m for m in api(read + resource) if m["id"] == key]
            assert len(found) == 1 and found[0][field] == "updated", resource
            trace.append([resource, found[0][field]])
            deleted = api(route, {"base_change_id": edited["new_change_id"]}, "DELETE")
            assert deleted["new_change_id"] >= edited["new_change_id"]
            assert not any(m["id"] == key for m in api(read + resource))
            trace.append(
                [
                    resource,
                    api(read + "stats")[
                        {
                            "accounts": "account",
                            "categories": "category",
                            "tags": "tag",
                            "transactions": "transaction",
                        }[resource]
                        + "_count"
                    ],
                ]
            )
    return trace


if __name__ == "__main__":
    a, b = run("P"), run("G")
    assert a == b, (a, b)
    print(len(a), "paired mobile checks passed")
