"""Review runtime tools/list responses with disposable tokens from both services."""

import argparse
import json
from pathlib import Path

from bench import launch


def capture(target):
    with launch(target, mcp_fixture=True) as (call, _):
        headers = {
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }

        def post(path, body, status=200):
            code, raw = call("POST", "/api/v1/" + path, body, headers)
            assert code == status, (target, path, code)
            return json.loads(raw)

        user = post(
            "auth/register",
            {
                "email": "mcp@example.org",
                "device_id": "phone",
                "password": "temporary-only",
            },
        )
        headers["Authorization"] = "Bearer " + user["access_token"]
        post(
            "write/ledgers",
            {"ledger_id": "book", "ledger_name": "Test", "currency": "CNY"},
        )
        reader = post("profile/pats", {"name": "read"}, 201)
        pat = post(
            "profile/pats", {"name": "test", "scopes": ["mcp:read", "mcp:write"]}, 201
        )
        headers["Authorization"] = "Bearer " + pat["token"]

        def rpc(method, **params):
            return post(
                "mcp", {"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
            )["result"]

        rpc(
            "initialize",
            protocolVersion="2025-06-18",
            clientInfo={"name": "test", "version": "1"},
            capabilities={},
        )
        tools = {}
        params = {}
        while True:
            page = rpc("tools/list", **params)
            for t in page["tools"]:
                name = t["name"]
                assert name not in tools
                schema = t["inputSchema"]
                tools[name] = (
                    sorted(schema.get("required", [])),
                    sorted(schema.get("properties", {})),
                )
            if not page.get("nextCursor"):
                break
            params = {"cursor": page["nextCursor"]}

        exercised = set()

        def invoke(tool_name, **params):
            name = tool_name
            exercised.add(name)
            result = rpc("tools/call", name=name, arguments=params)
            assert not result.get("isError"), (target, name)
            if name == "read_attachment":
                return json.loads(result["content"][0]["text"])
            values = [json.loads(part["text"]) for part in result["content"]]
            if name in {
                "list_ledgers",
                "list_accounts",
                "list_tags",
                "list_categories",
                "list_ledger_members",
                "list_operations",
                "list_transaction_sources",
                "search",
                "list_budgets",
            }:
                return values
            return values[0]

        book = {"ledger_id": "book"}
        args = dict(**book, amount=5, happened_at="2026-01-15T12:00:00Z", note="sample")
        args["idempotency_key"] = "fixture-1"
        receipt = "operation_id"
        first = invoke("create_transaction", **args)
        assert (
            first[receipt]
            and first[receipt] == invoke("create_transaction", **args)[receipt]
        )
        (ledger,) = invoke("list_ledgers")
        transactions = invoke("list_transactions", **book)
        assert transactions["total"] == 1 and not transactions["has_more"]
        transactions = transactions["items"]
        (tx,) = transactions
        stats = invoke("get_ledger_stats", **book)
        summary = invoke(
            "get_analytics_summary", period="2026-01", scope="month", **book
        )
        tags = invoke("list_tags", **book)
        assert [t["name"] for t in tags] == ["MCP"]
        assert (
            invoke("list_accounts", **book) == invoke("list_categories", **book) == []
        )
        history = invoke("get_net_worth_history", **book)
        (member,) = invoke("list_ledger_members", **book)
        facts = {
            "ledger": ledger.get("ledger_id", ledger.get("id")),
            "currency": ledger["currency"],
            "role": member["role"],
            "count": stats["transaction_count"],
            "amount": tx["amount"],
            "note": tx["note"],
            "expense": summary["expense"],
            "income": summary["income"],
            "series": history["series"],
        }
        assert facts == {
            "ledger": "book",
            "currency": "CNY",
            "role": "owner",
            "count": 1,
            "amount": 5,
            "note": "sample",
            "expense": 5,
            "income": 0,
            "series": [],
        }, facts
        headers["Authorization"] = "Bearer " + reader["token"]
        available = {t["name"] for t in rpc("tools/list")["tools"]}
        assert ("create_transaction" in available) == (target == "P")
        args["amount"] = 9
        args["idempotency_key"] = "fixture-2"
        denied = post(
            "mcp",
            {
                "jsonrpc": "2.0",
                "id": 2,
                "method": "tools/call",
                "params": {"name": "create_transaction", "arguments": args},
            },
        )
        assert "error" in denied or denied["result"].get("isError")
        assert invoke("get_ledger_stats", **book)["transaction_count"] == 1
        headers["Authorization"] = "Bearer " + pat["token"]
        assert first["sync_id"] == tx["sync_id"] and first["created_count"] == 1
        assert (
            first["status"] == "created"
            and first["results"][0]["entity_id"] == tx["sync_id"]
        )

        def refused(name, **params):
            exercised.add(name)
            result = rpc("tools/call", name=name, arguments=params)
            assert result.get("isError"), (target, name)

        invoke(
            "create_transaction",
            amount=12,
            happened_at="2026-01-16T00:01:00+08:00",
            note="50% off",
            idempotency_key="retry-2",
            exclude_from_stats=True,
        )
        page = invoke("list_transactions", limit=1)
        assert (
            page["total"] == 2 and page["has_more"] and page["items"][0]["amount"] == 12
        )
        cursor = page["next_cursor"]
        end = invoke("list_transactions", limit=1, cursor=cursor)
        assert not end["has_more"] and end["items"][0]["amount"] == 5
        refused("list_transactions", cursor=cursor, q="different")
        for filters, want in [
            ({"q": "%"}, 1),
            ({"include_excluded": False}, 1),
            ({"min_amount": 6, "max_amount": 11}, 0),
            (
                {
                    "date_from": "2026-01-16",
                    "date_to": "2026-01-16",
                    "time_zone": "Asia/Shanghai",
                },
                1,
            ),
            ({"tag_id": tags[0]["id"]}, 2),
            ({"category_ids": ["absent"]}, 0),
        ]:
            assert invoke("list_transactions", **filters)["total"] == want, (
                target,
                filters,
            )
        invoke(
            "create_transaction",
            amount=4,
            happened_at="2026-01-17T12:00:00Z",
            tx_type="income",
            idempotency_key="retry-3",
        )
        refused("list_transactions", cursor=cursor)
        refused("create_transaction", amount=1, tx_type="transfer", ledger_id="book")
        assert invoke("get_ledger_stats")["transaction_count"] == 3
        assert invoke("get_active_ledger") == {
            "id": "book",
            "name": "Test",
            "currency": "CNY",
        }
        detail = invoke("get_transaction", sync_id=tx["sync_id"])
        assert (
            detail["note"] == "sample"
            and detail["ledger_id"] == "book"
            and detail["revision"] == tx["revision"]
        )
        assert [r["sync_id"] for r in invoke("search", q="samPle")] == [tx["sync_id"]]
        headers["Authorization"] = "Bearer " + user["access_token"]
        write = "write/ledgers/book/"
        post(
            write + "budgets",
            {
                "type": "total",
                "period": "monthly",
                "amount": 100,
                "start_day": 1,
                "enabled": True,
                "base_change_id": 0,
            },
        )
        for name, amount in [("Cash", 100), ("Bank", 50)]:
            post(
                write + "accounts",
                {
                    "name": name,
                    "account_type": "bank_card",
                    "currency": "CNY",
                    "initial_balance": amount,
                    "base_change_id": 0,
                },
            )
        post(
            write + "categories",
            {"name": "Food", "kind": "expense", "base_change_id": 0},
        )
        headers["Authorization"] = "Bearer " + pat["token"]
        ctx = invoke("get_bookkeeping_context")
        assert (
            ctx["selected_ledger_id"] == "book"
            and ctx["role"] == "owner"
            and not ctx["selection_required"]
        )
        assert len(ctx["dictionary"]["accounts"]) == 2
        accounts = {
            a["name"]: a["id"]
            for a in invoke("list_accounts", account_type="bank_card")
        }
        assert sorted(accounts) == ["Bank", "Cash"]
        (category,) = invoke("list_categories", kind="expense")
        assert category["name"] == "Food"
        (budget,) = invoke("list_budgets")
        assert budget["amount"] == 100 and budget["remaining"] == max(
            0, 100 - budget["spent"]
        )
        invoke(
            "create_transaction",
            amount=8,
            account_id=accounts["Cash"],
            category_id=category["id"],
            tags=["market"],
            happened_at="2026-02-01T08:00:00Z",
            idempotency_key="spend",
        )
        invoke(
            "create_transaction",
            amount=10,
            tx_type="transfer",
            from_account_id=accounts["Cash"],
            to_account_id=accounts["Bank"],
            happened_at="2026-02-02T08:00:00Z",
            idempotency_key="transfer",
        )
        assert (
            invoke("list_transactions", category_ids=[category["id"]], account="Cash")[
                "total"
            ]
            == 1
        )
        assert invoke("list_transactions", account_id=accounts["Cash"])["total"] == 2
        balance = invoke(
            "get_account_balances", at="2026-02-01", time_zone="Asia/Shanghai"
        )
        assert {a["name"]: a["balance"] for a in balance["accounts"]} == {
            "Bank": 50,
            "Cash": 92,
        }
        latest = invoke("get_account_balances", scope="visible")
        assert {a["name"]: a["balance"] for a in latest["accounts"]} == {
            "Bank": 60,
            "Cash": 82,
        }
        assert latest["totals_by_currency"]["CNY"]["net_worth"] == 142
        worth = invoke(
            "get_net_worth_history", time_zone="Asia/Shanghai", base_currency="CNY"
        )
        assert worth["series"][-1]["net_worth"] == 142 and worth["revision"] > 0
        headers["Authorization"] = "Bearer " + user["access_token"]
        post(
            "write/ledgers",
            {"ledger_id": "other", "ledger_name": "Other", "currency": "CNY"},
        )
        invite = post("ledgers/book/invites", {"role": "editor"}, 201)
        headers.pop("Authorization")
        guest = post(
            "auth/register",
            {
                "email": "editor@example.org",
                "device_id": "second",
                "password": "temporary-only",
            },
        )
        headers["Authorization"] = "Bearer " + guest["access_token"]
        outsider = post("profile/pats", {"name": "outsider"}, 201)
        headers["Authorization"] = "Bearer " + outsider["token"]
        assert not invoke("search", q="sample")
        assert not invoke("list_ledgers")
        if target == "P":
            assert invoke("list_transactions", **book)["total"] == 0
        else:
            refused("list_transactions", **book)
        headers["Authorization"] = "Bearer " + guest["access_token"]
        post("invites/" + invite["code"] + "/accept", {})
        guest_pat = post("profile/pats", {"name": "editor"}, 201)
        headers["Authorization"] = "Bearer " + guest_pat["token"]
        refused("get_account_balances", ledger_id="book", scope="visible")
        assert not invoke("get_account_balances", scope="visible")["accounts"]
        assert invoke("get_bookkeeping_context", **book)["pat_scopes"] == ["mcp:read"]
        assert all(
            a["initial_balance"] == 0 for a in invoke("list_accounts", ledger_id="book")
        )
        headers["Authorization"] = "Bearer " + pat["token"]
        choice = invoke("get_bookkeeping_context")
        assert choice["selection_required"] and choice["selected_ledger_id"] is None
        choice = invoke("create_transaction", amount=100, idempotency_key="ambiguous")
        assert choice["status"] == "ledger_required"
        assert sorted(i["id"] for i in choice["candidates"]) == ["book", "other"]
        assert ctx["pat_scopes"] == ["mcp:read", "mcp:write"]
        assert invoke("get_ledger_stats", **book)["transaction_count"] == 5
        facts.update(
            balance=latest["totals_by_currency"],
            capabilities=sorted(ctx["capabilities"]),
            batch_limits=(ctx["max_batch_transactions"], ctx["atomic_chunk_size"]),
            ctx_keys=sorted(ctx),
            ledger_keys=sorted(ledger),
            member_keys=sorted(member),
            category_keys=sorted(category),
            stats_keys=sorted(stats),
            summary_keys=sorted(summary),
            balance_keys=sorted(latest["accounts"][0]),
            coverage_keys=sorted(latest["coverage"]),
            page_keys=sorted(page),
            dict_keys=sorted(ctx["dictionary"]),
            detail_keys=sorted(detail),
            tx_keys=sorted(tx),
            budget_keys=sorted(budget),
            history_keys=sorted(worth),
        )
        facts["workflow"] = workflow(
            target, rpc, invoke, refused, book, accounts, category, budget
        )
        untested = set(tools) - exercised - {"list_members", "get_member_stats"}
        assert not untested, sorted(untested)
        return tools, facts


def workflow(target, rpc, call, refused, book, accounts, category, budget):
    def run(tool, **kwargs):
        result = call(tool, **book, **kwargs)
        print(
            "checked",
            target,
            tool,
            result.get("status") if isinstance(result, dict) else len(result),
            flush=True,
        )
        return result

    facts = {}
    items = [
        {"amount": n, "happened_at": "2026-02-03T12:00:00Z", "note": "bulk"}
        for n in [2, 3]
    ]
    batch = run("create_transactions", transactions=items, idempotency_key="bulk-test")
    assert batch["created_count"] == 2
    op = batch["operation_id"]
    assert (
        run("create_transactions", transactions=items, idempotency_key="bulk-test")[
            "operation_id"
        ]
        == op
    )
    assert call("get_operation", operation_id=op)["completed_steps"] == 1
    assert call("retry_operation", operation_id=op)["sync_ids"] == batch["sync_ids"]
    assert any(r["operation_id"] == op for r in run("list_operations"))
    first = batch["sync_ids"][0]
    rev = run("get_transaction", sync_id=first)["revision"]
    run("update_transaction", sync_id=first, amount=9, expected_revision=rev)
    assert run("get_transaction", sync_id=first)["amount"] == 9
    refused(
        "update_transaction", **book, sync_id=first, amount=10, expected_revision=rev
    )
    assert run("delete_transaction", sync_id=first)["status"] == "confirmation_required"
    run("delete_transaction", sync_id=first, confirm=True)
    assert run("list_transactions", q="bulk")["total"] == 1
    facts["batch"] = batch["sync_ids"] != []
    import base64

    assert len(run("list_changes", limit=1)["items"]) == 1
    run("create_category", name="Travel", kind="expense")
    for what, data in [
        ("category", {"name": "Other", "kind": "expense"}),
        (
            "account",
            {"name": "Savings", "account_type": "bank_card", "currency": "CNY"},
        ),
        ("tag", {"name": "Trip"}),
    ]:
        run("manage_" + what, action="create", data=data)
    run("manage_budget", action="update", budget_id=budget["id"], data={"amount": 120})
    call("update_budget", budget_id=budget["id"], amount=123)
    run("manage_ledger", action="update", data={"ledger_name": "Updated"})
    facts["budget"] = call("list_budgets")[0]["amount"]
    key = batch["sync_ids"][1]
    source = {"source_system": "bank", "source_id": "a1"}
    ref = run("link_transaction_source", source=source, sync_id=key)
    assert run("list_transaction_sources", sync_id=key)[0]["id"] == ref["id"]
    run("unlink_transaction_source", reference_id=ref["id"], confirm=True)
    assert not run("list_transaction_sources", sync_id=key)
    blob = b"date,type,amount,note,id,category\n2026-02-04,expense,12,lunch,row1,Food\n"
    file = run(
        "upload_attachment",
        file_name="test.csv",
        mime_type="text/csv",
        content_base64=base64.b64encode(blob).decode(),
    )
    facts["hash"] = call("read_attachment", file_id=file["file_id"])["sha256"]
    facts["attached"] = len(run("list_attachments")["items"])
    rec = run("save_review_item", data={"question": "test", "transaction_ids": [key]})
    assert call("get_workflow_record", record_id=rec["id"])["status"] == "open"
    assert run("list_workflow_records", kind="review_item")["total"] == 1
    refused(
        "save_review_item",
        **book,
        record_id=rec["id"],
        expected_revision=12,
        data={"question": "bad"},
    )
    bal = {
        "account_id": accounts["Cash"],
        "at": "2026-04-01",
        "actual_balance": 82,
        "time_zone": "UTC",
    }
    facts["diff"] = run("reconcile_account", **bal)["difference"]
    assert (
        run(
            "save_reconciliation_checkpoint", **bal, confirm=True, source_system="bank"
        )["status"]
        == "confirmed"
    )
    rule = run(
        "save_classification_rule",
        data={
            "name": "test",
            "confirmed": True,
            "note_contains": "bulk",
            "category_id": category["id"],
        },
        confirm=True,
    )
    prev = call(
        "apply_classification_rule",
        rule_id=rule["id"],
        expected_revision=rule["revision"],
    )
    assert len(prev["items"]) == 1
    assert (
        call(
            "execute_classification_preview",
            preview_id=prev["preview_id"],
            confirm=True,
        )["status"]
        == "completed"
    )
    assert run("get_transaction", sync_id=key)["category_id"] == category["id"]
    recurring = {
        "name": "rent",
        "frequency": "monthly",
        "time_zone": "UTC",
        "starts_at": "2035-01-01T10:00:00Z",
        "transaction": {"tx_type": "expense", "amount": 4},
    }
    rr = run("manage_recurring_rule", action="create", data=recurring, confirm=True)
    assert run("run_due_recurring_rules")["results"] == []
    run(
        "manage_recurring_rule",
        action="pause",
        record_id=rr["id"],
        expected_revision=rr["revision"],
        confirm=True,
    )
    mapping = {
        "tx_type": "type",
        "amount": "amount",
        "happened_at": "date",
        "note": "note",
        "category_name": "category",
    }
    parsed = call(
        "preview_import_file", file_id=file["file_id"], mapping=mapping, time_zone="UTC"
    )
    assert parsed["status"] == "ready", parsed["errors"]
    facts["csv"] = parsed["status"]
    plan = run(
        "preview_import",
        candidates=[
            {
                "transaction": {
                    "amount": 19,
                    "note": "imported",
                    "happened_at": "2026-03-01T00:00:00Z",
                },
                "sources": [source],
            }
        ],
    )
    assert plan["status"] == "ready"
    version = {"plan_id": plan["id"], "expected_revision": plan["revision"]}
    assert call("execute_import_plan", **version)["status"] == "confirmation_required"
    applied = call("execute_import_plan", **version, confirm=True)
    assert applied["status"] == "completed"
    assert run("list_transactions", q="imported")["total"] == 1
    assert call("undo_import_plan", **version, confirm=True)["status"] == "completed"
    assert run("list_transactions", q="imported")["total"] == 0
    import hashlib

    tags = {v["name"]: v["id"] for v in run("list_tags")}
    both = run("analyze_transactions", filters={"tag_ids": [tags["MCP"], tags["Trip"]]})
    assert both["totals"]["transaction_count"] == 0
    report = run(
        "analyze_transactions",
        group_by="member",
        filters={"note_contains": "bulk"},
        comparison={"tx_type": "income"},
    )
    assert report["totals"]["expense"] == 3 and report["total_groups"] == 1
    facts["comparison"] = report["difference"]
    for group in ("day", "week", "month", "category", "account", "tag", "type", "none"):
        result = run(
            "analyze_transactions",
            group_by=group,
            category_level="top" if group == "category" else "leaf",
        )
        facts[group] = (result["totals"], result["total_groups"])
    export = run("export_transactions", tx_type="expense")
    facts["export"] = export["row_count"]
    csv = rpc("resources/read", uri=export["resource_uri"])["contents"][0]["text"]
    assert (
        hashlib.sha256(csv.encode()).hexdigest() == export["sha256"] and "bulk" in csv
    )
    data = rpc("resources/read", uri="beecount://attachments/" + file["file_id"])[
        "contents"
    ][0]
    assert base64.b64decode(data["blob"]) == blob
    refused("parse_receipt", file_id=file["file_id"])
    for tool in ("parse_and_create_from_text", "preview_text_transactions"):
        refused(tool, **book, text="Lunch 20")
    return facts


def report(a, b):
    common = sorted(a.keys() & b.keys())
    lines = [
        "# MCP 工具清单",
        "",
        f"读写令牌可见工具共 {len(a)} 个官方工具、{len(b)} 个 Go 工具，{len(common)} 个同名。仅比较顶层参数名和必填集合。行为差异见 [MCP 审查](MCP_REVIEW.md)。",
        "",
        "| 同名工具 | 官方必填 | Go 必填 | 仅官方参数 | 仅 Go 参数 |",
        "|---|---|---|---|---|",
    ]

    def names(items):
        return "、".join(f"`{i}`" for i in sorted(items)) or "无"

    for key in common:
        ra, pa = a[key]
        rb, pb = b[key]
        lines.append(
            f"| `{key}` | {names(ra)} | {names(rb)} | {names(set(pa) - set(pb))} | {names(set(pb) - set(pa))} |"
        )
    for title, items in [
        ("仅官方", a.keys() - b.keys()),
        ("仅 Go", b.keys() - a.keys()),
    ]:
        lines.extend(["", f"## {title}提供的工具名称（{len(items)}）", ""])
        lines.extend(f"- `{name}`" for name in sorted(items))
    return "\n".join(lines) + "\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--update", action="store_true")
    args = parser.parse_args()
    a, expected = capture("P")
    b, actual = capture("G")
    assert expected == actual, {
        k: (v, actual[k]) for k, v in expected.items() if v != actual[k]
    }
    path = Path(__file__).with_name("MCP_TOOLS.md")
    text = report(a, b)
    if args.update:
        path.write_text(text)
    elif text != path.read_text():
        raise SystemExit("Review MCP tool changes with python mcp_diff.py --update")
    print("MCP differential passed", len(a), len(b), len(a.keys() & b.keys()))
