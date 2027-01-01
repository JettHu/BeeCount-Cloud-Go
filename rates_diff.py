"""Compare both HTTP implementations against one deterministic loopback feed."""

import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from bench import launch


class Feed(BaseHTTPRequestHandler):
    calls = 0

    def log_message(self, *args):
        pass

    def do_GET(self):
        assert self.path == "/v1/latest?base=CNY"
        assert not self.headers.get("Authorization")
        Feed.calls += 1
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"date":"2026-01-10","rates":{"usd":0.125,"JPY":"20"}}')


def run(target, url):
    with launch(target, rate_upstream=url) as (call, _):
        headers = {"Content-Type": "application/json"}

        def api(path, body=None, status=200, method=None):
            code, raw = call(
                method or ("POST" if body else "GET"), "/api/v1/" + path, body, headers
            )
            assert code == status, (target, path, code)
            if code == 200:
                return json.loads(raw)

        a = api(
            "auth/register",
            {
                "email": "report@example.org",
                "device_id": "test",
                "password": "temporary-only",
            },
        )
        headers["Authorization"] = "Bearer " + a["access_token"]
        api("profile/me", {"primary_currency": "CNY"}, method="PATCH")
        api(
            "write/ledgers",
            {"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"},
        )
        for code, amount in [("CNY", 100), ("USD", 10)]:
            api(
                "write/ledgers/family/accounts",
                {
                    "name": code,
                    "account_type": "bank_card",
                    "currency": code,
                    "initial_balance": amount,
                    "base_change_id": 0,
                },
            )
        api("read/exchange-rates?base=123", status=422)
        rates = api("read/exchange-rates?base=cny")
        assert rates == api("read/exchange-rates?base=CNY")
        assert rates.pop("fetched_at")
        assert rates == {
            "base": "CNY",
            "source": "custom",
            "rate_date": "2026-01-10",
            "rates": {"USD": "0.125", "JPY": "20"},
            "stale": False,
        }
        result = api("read/workspace/net-worth-history?ledger_id=family")
        assert result["multi_currency"] and result["series"][-1]["net_worth"] == 180, (
            result
        )
        write = "write/exchange-rate-overrides"
        pair = {"base_currency": "cny", "quote_currency": "usd"}
        delete = write + "?base_currency=cny&quote_currency=Usd"
        read = "read/exchange-rate-overrides"
        assert api(read) == []
        for value in [
            None,
            7,
            "",
            "0",
            "-1",
            "1e-6",
            "1e9",
            "NaN",
            "inf",
            "0x1p2",
            "1" * 33,
        ]:
            api(write, dict(**pair, rate=value), method="PUT", status=422)
        for code in ["cn", "usD", "C1Y", "ABCDEFGHI"]:
            api(
                write,
                {"base_currency": code, "quote_currency": "USD", "rate": "7"},
                method="PUT",
                status=422,
            )
        api(write, method="DELETE", status=422)
        api(delete, method="DELETE", status=404)
        assert api(read) == []
        created = api(write, dict(**pair, rate="7.50"), method="PUT")
        key = created["sync_id"]
        assert key.startswith("rate-")

        def expected(rate):
            return {
                "sync_id": key,
                "base_currency": "CNY",
                "quote_currency": "USD",
                "rate": rate,
            }

        assert created == expected("7.50")
        assert api(write, dict(**pair, rate="7"), method="PUT") == expected("7")
        rows = api(read)
        assert len(rows) == 1 and rows[0].pop("updated_at") and rows[0] == expected("7")

        def changes():
            return [
                c
                for c in api("sync/pull?since=0")["changes"]
                if c["entity_type"] == "exchange_rate_override"
            ]

        change = changes()[-1]
        assert (
            change["scope"] == "user"
            and change["ledger_id"] == "__user_global__"
            and change["entity_sync_id"] == key
        ), change
        payload = change["payload"]
        assert payload.pop("updatedAt") and payload == {
            "syncId": key,
            "baseCurrency": "CNY",
            "quoteCurrency": "USD",
            "rate": "7",
        }
        assert (
            api("read/workspace/net-worth-history?ledger_id=family")["series"][-1][
                "net_worth"
            ]
            == 170
        )
        assert api(delete, method="DELETE") == expected(None)
        assert api(read) == []
        tomb = changes()[-1]
        assert (
            tomb["action"] == "delete"
            and tomb["entity_sync_id"] == key
            and not tomb["payload"]
        )
        assert api("read/workspace/net-worth-history?ledger_id=family") == result
        api(delete, method="DELETE", status=404)
        for currency, value in [("USD", "1.1e-6"), ("BTC", "999999999.99")]:
            row = api(
                write,
                {"base_currency": "CNY", "quote_currency": currency, "rate": value},
                method="PUT",
            )
            assert row["rate"] == value and row["sync_id"] != key
        assert [row["quote_currency"] for row in api(read)] == ["BTC", "USD"]
        return result


if __name__ == "__main__":
    with ThreadingHTTPServer(("127.0.0.1", 0), Feed) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            url = "http://127.0.0.1:" + str(server.server_port)
            assert run("P", url) == run("G", url)
            assert Feed.calls == 2, Feed.calls
        finally:
            server.shutdown()
            thread.join()
    print("Exchange rate proxy, caching and conversion passed")
