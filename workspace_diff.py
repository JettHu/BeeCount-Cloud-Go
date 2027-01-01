"""Compare authenticated workspace reports to the official Python server."""

import json, csv, io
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
            assert code == status, (target, path, code, raw[:300])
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
        api("notifications", status=403)
        web = api(
            "auth/login",
            dict(
                email="a@example.org",
                password="temporary-only",
                device_id="web",
                client_type="web",
            ),
        )
        mobile = headers.copy()
        headers["Authorization"] = "Bearer " + web["access_token"]
        assert api("notifications") == []
        api("notifications/read", dict(ids=["not-active"]), status=204)
        headers.update(mobile)
        api("write/ledgers", dict(ledger_id="book", ledger_name="Test", currency="CNY"))
        ids = {}
        for route, body in [
            (
                "accounts",
                dict(
                    name="Cash",
                    account_type="bank_card",
                    currency="CNY",
                    initial_balance=40,
                ),
            ),
            ("categories", dict(name="Food", kind="expense")),
            ("tags", dict(name="Trip")),
            (
                "transactions",
                dict(
                    tx_type="expense",
                    amount=5,
                    category_name="Food",
                    account_name="Cash",
                    tags=["Trip"],
                    note="Lunch",
                    attachments=[
                        dict(fileName="receipt.jpg", originalName="Lunch.jpg")
                    ],
                    happened_at="2024-01-01T16:00:00Z",
                ),
            ),
        ]:
            x = api("write/ledgers/book/" + route, body | dict(base_change_id=0))
            ids[route] = x["entity_id"]
        assert api("web-config") == dict(
            project_partnerships_enabled=True, ai_domestic_only=False
        )
        summary = api("read/summary?ledger_id=book")
        assert summary["balance"] == -5 and summary["transaction_count"] == 1
        ws = "read/workspace/"
        accounts = api(ws + "accounts")
        assert accounts[0]["balance"] == 35 and accounts[0]["tx_count"] == 1, accounts
        assert api(ws + "categories?q=Foo")[0]["name"] == "Food"
        assert api(ws + "tags")[0]["expense_total"] == 5
        assert api(ws + "ledger-counts")["distinct_days"] == 1
        for query in (
            "?q=lunch",
            "?account_sync_id=" + ids["accounts"],
            "?tx_sync_id=" + ids["transactions"],
            "?amount_min=5&amount_max=5",
        ):
            page = api(ws + "transactions" + query)
            assert (
                page["total"] == 1
                and page["items"][0]["created_by_email"] == "a@example.org"
            ), page
        assert api(ws + "transactions?amount_min=6")["total"] == 0
        assert api(ws + "transactions?offset=1")["items"] == []
        gallery = api(ws + "attachments?ledger_id=book&q=receipt")
        assert gallery["total"] == 1 and gallery["items"][0]["status"] == "pending", (
            gallery
        )

        def export():
            code, data = call(
                "GET",
                "/api/v1/" + ws + "transactions.csv?lang=en&tz_offset_minutes=480",
                None,
                headers,
            )
            assert code == 200
            return list(csv.reader(io.StringIO(data.decode("utf-8-sig"))))

        rows = export()
        assert (
            rows[1][3:6] == ["5.00", "CNY", "Cash"]
            and rows[1][9].strip() == "2024-01-02 00:00:00"
        ), rows
        story_path = "read/ledgers/book/annual-story?year=2024&zone=Asia%2FShanghai"
        assert api(story_path + "&preview=true") == dict(active=1, entries=1)
        story = api(story_path)
        assert (
            story["totals"] == ["0", "500"]
            and story["days"][1] == 1
            and story["categories"][0]["name"] == "Food"
        )
        assert "Lunch" not in str(story) and "Cash" not in str(story)
        assert api(story_path.replace("2024", "2025")) is None
        api(story_path.replace("Asia%2FShanghai", "Invalid"), status=422)
        inv = api(
            "ledgers/book/invites", dict(role="editor", expires_in_hours=24), status=201
        )
        original = headers.copy()
        login("b@example.org", "b")
        assert api(ws + "transactions?ledger_id=book")["total"] == 0
        assert len(export()) == 1
        api("invites/" + inv["code"] + "/accept", {})
        assert api(ws + "transactions")["total"] == 1
        assert not api(ws + "accounts")
        api(
            "write/ledgers/book/transactions",
            dict(
                tx_type="income",
                amount=6,
                happened_at="2024-01-03T00:00:00Z",
                base_change_id=0,
            ),
        )
        member = headers.copy()
        headers.update(original)
        both = api(ws + "transactions")
        assert (
            both["total"] == 2
            and both["items"][0]["created_by_email"] == "b@example.org"
        ), both
        assert api(ws + "ledger-counts")["distinct_days"] == 2

        headers.update(member)
        api("write/ledgers/book", method="DELETE", status=404)
        headers.update(original)
        deleted = api("write/ledgers/book", method="DELETE")
        assert deleted["entity_id"] == "book"
        assert api(ws + "transactions")["total"] == 0
        assert api("read/ledgers") == []
        assert any(
            c["entity_type"] == "ledger_snapshot" and c["action"] == "delete"
            for c in api("sync/pull?since=0")["changes"]
        )
        headers.update(member)
        assert api(ws + "ledger-counts")["tx_count"] == 0


if __name__ == "__main__":
    for target in ("P", "G"):
        run(target)
