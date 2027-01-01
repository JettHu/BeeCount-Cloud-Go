"""Disposable PAT management parity and Go Streamable HTTP authorization checks."""

import json
from bench import launch


def run(target):
    with launch(target) as (call, _):
        headers = {"Content-Type": "application/json"}

        def api(path, data=None, method=None, status=200):
            code, raw = call(
                method or ("POST" if data is not None else "GET"),
                "/api/v1/" + path,
                data,
                headers,
            )
            assert code == status, (target, path, code)
            if raw:
                return json.loads(raw)

        def login(email, device):
            headers.clear()
            headers["Content-Type"] = "application/json"
            user = api(
                "auth/register",
                dict(email=email, device_id=device, password="temporary-only"),
            )
            headers["Authorization"] = "Bearer " + user["access_token"]

        login("a@example.org", "a")
        api("write/ledgers", dict(ledger_id="book", ledger_name="Test", currency="CNY"))
        original = headers.copy()
        path = "profile/pats"
        pat = api(path, dict(name="Test"), status=201)
        key = pat["token"]
        assert (
            key.startswith("bcmcp_")
            and pat["prefix"] == key[:14]
            and pat["scopes"] == ["mcp:read"]
        )
        item = path + "/" + pat["id"]
        listed = api(path)
        assert len(listed) == 1 and "token" not in listed[0]
        assert api("profile/mcp-calls")["total"] == 0
        login("b@example.org", "b")
        assert api(path) == []
        api(item, {}, method="PATCH", status=404)
        headers = original

        def rpc(method, params, status=200):
            c, r = call(
                "POST",
                "/api/v1/mcp",
                dict(jsonrpc="2.0", id=1, method=method, params=params),
                {
                    "Content-Type": "application/json",
                    "Accept": "application/json, text/event-stream",
                    "Authorization": "Bearer " + key,
                },
            )
            assert c == status, (method, c)
            return json.loads(r)

        if target == "G":
            rpc(
                "initialize",
                dict(
                    protocolVersion="2025-06-18",
                    clientInfo={"name": "test", "version": "1"},
                    capabilities={},
                ),
            )
            names = {i["name"] for i in rpc("tools/list", {})["result"]["tools"]}
            assert "list_ledgers" in names and "create_transaction" not in names
            assert (
                "book"
                in rpc("tools/call", dict(name="list_ledgers", arguments={}))["result"][
                    "content"
                ][0]["text"]
            )
            assert "error" in rpc(
                "tools/call", dict(name="create_transaction", arguments={})
            )
        updated = api(
            item, dict(name="Updated", scopes=["mcp:read", "mcp:write"]), method="PATCH"
        )
        assert updated["name"] == "Updated" and "token" not in updated
        if target == "G":
            args = dict(
                ledger_id="book",
                amount=5,
                note="private note",
                operation_id="example",
                happened_at="2026-01-01T12:00:00Z",
            )
            for _ in range(2):
                result = rpc(
                    "tools/call", dict(name="create_transaction", arguments=args)
                )
                assert "result" in result and not result["result"].get("isError"), (
                    result
                )
            assert api("read/ledgers/book")["transaction_count"] == 1
            logs = api("profile/mcp-calls")
            assert (
                logs["total"] == 3
                and "private note" not in str(logs)
                and key not in str(logs)
            )

            def report(name, **params):
                res = rpc("tools/call", dict(name=name, arguments=params))["result"]
                assert not res.get("isError"), res
                return json.loads(res["content"][0]["text"])

            params = dict(
                ledger_id="book", scope="month", period="2026-01", tz_offset_minutes=480
            )
            summary = report("get_analytics_summary", **params)
            assert summary["expense"] == 5 and summary["transaction_count"] == 1
            assert (
                report("get_member_stats", **params)["items"][0]["expense_total"] == 5
            )
            api(
                "write/ledgers/book/accounts",
                dict(
                    name="Wallet",
                    account_type="bank_card",
                    currency="CNY",
                    initial_balance=75,
                ),
            )
            history = report("get_net_worth_history", ledger_id="book")
            assert history["series"][-1]["net_worth"] == 75, history
            api(
                "write/ledgers/book/accounts",
                dict(
                    name="USD",
                    account_type="bank_card",
                    currency="USD",
                    initial_balance=10,
                ),
            )
            multi = report("get_net_worth_history", base_currency="CNY")
            assert multi["series"] == [] and multi["missing_conversion_currencies"] == [
                "USD"
            ]
            assert multi["series_by_currency"][-1]["by_currency"]["USD"]["assets"] == 10
            for name in (
                "get_analytics_summary",
                "get_member_stats",
                "get_net_worth_history",
            ):
                assert rpc(
                    "tools/call",
                    dict(name=name, arguments={"ledger_id": "inaccessible"}),
                )["result"]["isError"]
        api(item, method="DELETE", status=204)
        assert api(path) == []
        if target == "G":
            rpc("tools/list", {}, 401)


if __name__ == "__main__":
    for target in ("P", "G"):
        run(target)
    print("PAT and MCP checks passed")
