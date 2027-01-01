"""Exercise official and Go AI routes against the same loopback-only model."""

import json
import base64
import secrets
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from bench import launch


class Mock(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def send_json(self, obj, status=200):
        data = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.server.calls.append((self.path, body))
        auth = self.headers.get("Authorization", "")
        if auth == "Bearer blocked":
            return self.send_json(dict(error=dict(message="denied")), 401)
        if auth == "Bearer limited":
            return self.send_json({}, 429)
        if auth != "Bearer " + self.server.key:
            return self.send_json({}, 403)
        if self.path == "/v1/models":
            return self.send_json(
                dict(
                    data=[
                        "zeta",
                        "text-embedding-v1",
                        dict(id="alpha", capabilities=["text", "vision"]),
                    ],
                    next_page_token="next",
                )
            )
        if self.path == "/v1/models?page_token=next":
            return self.send_json(dict(models=["alpha", "beta"]))
        if self.path == "/v1/audio/transcriptions":
            return self.send_json(dict(text=""))
        if self.path != "/v1/chat/completions":
            return self.send_json({}, 404)
        req = json.loads(body)
        reply = "OK"
        if req["model"] in ("draft", "picture"):
            msg = json.dumps(req["messages"], ensure_ascii=False)
            if "mcp-lunch" in msg:
                reply = '{"tx_drafts":[{"amount":11,"happened_at":"2026-03-05T12:00:00Z","type":"expense","currency":"CNY","note":"lunch","category_name":"Food"}]}'
            elif "bad-schema" in msg:
                reply = '{"unexpected":[]}'
            elif "bad-json" in msg:
                reply = "not JSON"
            elif "provider-down" in msg:
                return self.send_json({}, 503)
            else:
                reply = json.dumps(
                    dict(
                        tx_drafts=[
                            dict(
                                amount=-12.5,
                                currency="$",
                                type="meal",
                                note=" lunch ",
                                tags=["x", "", None],
                                confidence="unknown",
                                category_name="Food",
                            ),
                            dict(
                                amount=4,
                                type="transfer",
                                currency="cny",
                                from_account_name="Card",
                                to_account_name="Cash",
                                confidence="high",
                            ),
                            dict(amount=8, type="income", currency="¥"),
                            dict(amount="bad"),
                            None,
                        ]
                    )
                )
        self.send_json(
            dict(
                choices=[
                    dict(
                        message=dict(role="assistant", content=reply),
                        finish_reason="stop",
                    )
                ]
            )
        )

    do_POST = do_GET


def run(target, mock, enabled=True):
    base = f"http://127.0.0.1:{mock.server_port}/v1"
    trace = []
    provider = dict(
        id="fixture",
        name="Local",
        baseUrl=base,
        apiKey=mock.key,
        textModel="alpha",
        visionModel="alpha",
        audioModel="audio",
    )
    with launch(target, mcp_fixture=True, ai_base=base if enabled else "") as (call, _):

        def api(path, data=None, status=200, method="POST", content="application/json"):
            headers = {"Content-Type": content}
            if token:
                headers["Authorization"] = "Bearer " + token
            code, raw = call(method, "/api/v1/" + path, data, headers)
            assert code == status, (target, path, code, status, raw[:180])
            return json.loads(raw) if raw else None

        token = None
        api("ai/discover-models", {}, 401)
        password = secrets.token_hex(16)
        token = api(
            "auth/register",
            dict(
                email="ai@example.org",
                password=password,
                device_id="phone",
            ),
        )["access_token"]
        if not enabled:
            for path in [
                "test-provider",
                "discover-models",
                "parse-tx-text",
                "parse-tx-image",
            ]:
                assert api("ai/" + path, provider, 503)["error_code"] == "AI_DISABLED"
            assert not mock.calls
            return

        def probe(path, data):
            result = api(path, data)
            assert isinstance(result.pop("latency_ms"), int)
            if result["error_message"]:
                assert mock.key not in result["error_message"]
                result["error_message"] = "<redacted>"
            trace.append(result)
            return result

        discover = "ai/discover-models"
        test = "ai/test-provider"
        assert [m["id"] for m in probe(discover, provider)["models"]] == [
            "alpha",
            "beta",
            "zeta",
        ]
        for value in [
            {},
            {"protocol": "onDevice"},
            {**provider, "apiKey": "blocked"},
            {**provider, "apiKey": "limited"},
        ]:
            assert not probe(discover, value)["success"]
        for cap in ["chat", "text", "vision", "speech"]:
            assert probe(test, dict(provider=provider, capability=cap))["success"]
        for value in [
            {},
            {**provider, "apiKey": "blocked"},
            {**provider, "apiKey": "limited"},
        ]:
            assert not probe(test, dict(provider=value, capability="text"))["success"]
        api(test, dict(provider=provider, capability="bad"), 422)
        if target == "G":
            before = len(mock.calls)
            for bad in [
                base + "/other",
                base + "?q=1",
                base.replace("127.0.0.1", "localhost"),
            ]:
                assert not api(discover, {**provider, "baseUrl": bad})["success"]
            assert len(mock.calls) == before
        parse = "ai/parse-tx-text"

        def failure(path, data, status, code, **kw):
            detail = api(path, data, status, **kw)
            assert detail["error_code"] == code, detail
            trace.append([status, code, detail["error"]["code"]])

        image = "ai/parse-tx-image"
        mime = "multipart/form-data; boundary=fixture"
        png = base64.b64decode(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
        )

        def upload(kind="image/png", data=png):
            return (
                b'--fixture\r\nContent-Disposition: form-data; name="ledger_id"\r\n\r\nbook\r\n'
                b'--fixture\r\nContent-Disposition: form-data; name="image"; filename="fixture.png"\r\n'
                b"Content-Type: "
                + kind.encode()
                + b"\r\n\r\n"
                + data
                + b"\r\n--fixture--\r\n"
            )

        failure(image, upload(), 400, "AI_NO_VISION_PROVIDER", content=mime)
        failure(image, upload("text/plain"), 400, "AI_IMAGE_TYPE_INVALID", content=mime)
        failure(
            image,
            upload(data=b"x" * ((5 << 20) + 1)),
            413,
            "AI_IMAGE_TOO_LARGE",
            content=mime,
        )
        failure(parse, dict(text="none"), 400, "AI_NO_CHAT_PROVIDER")
        api(parse, dict(text=""), 422)
        api(parse, dict(text="x" * 5001), 422)
        api(parse, dict(text="ok", locale="xx"), 422)
        api(
            "write/ledgers",
            dict(ledger_id="book", ledger_name="Private title", currency="CNY"),
        )
        write = "write/ledgers/book/"
        api(
            write + "accounts",
            dict(
                name="Card",
                account_type="bank_card",
                currency="CNY",
                initial_balance=72635.31,
                base_change_id=0,
            ),
        )
        api(write + "categories", dict(name="Food", kind="expense", base_change_id=0))
        cfg = dict(
            providers=[{**provider, "textModel": "draft", "visionModel": "picture"}],
            binding=dict(textProviderId="fixture", visionProviderId="fixture"),
        )
        api("profile/me", dict(ai_config=cfg), method="PATCH")
        data = dict(text="lunch 12", ledger_id="book")
        parsed = api(parse, data)
        assert len(parsed["tx_drafts"]) == 3
        trace.append(parsed)
        messages = json.dumps(json.loads(mock.calls[-1][1])["messages"])
        assert "lunch 12" in messages and "Card" in messages and "Food" in messages
        if target == "G":
            assert all(
                word not in messages
                for word in ("72635.31", "Private title", mock.key, "ai@example.org")
            )
            count = len(mock.calls)
            api(parse, dict(text="x", ledger_id="other"), 403)
            assert len(mock.calls) == count
        for text, code, status in [
            ("bad-schema", "AI_SCHEMA_INVALID", 422),
            ("bad-json", "AI_PARSE_FAILED", 422),
            ("provider-down", "AI_PROVIDER_ERROR", 502),
        ]:
            failure(parse, dict(text=text), status, code)
        assert api("read/ledgers/book/transactions", method="GET") == []
        result = api(image, upload(), content=mime)
        assert result["tx_drafts"] == parsed["tx_drafts"]
        assert base64.b64encode(png) in mock.calls[-1][1]
        assert api("read/ledgers/book/transactions", method="GET") == []
        trace.append(result["tx_drafts"])
        batch = dict(
            attach_image_id=result["image_id"],
            auto_ai_tag=False,
            transactions=[
                dict(tx_type="expense", amount=v, happened_at="2026-03-02T00:00:00Z")
                for v in (1, 2)
            ],
        )
        saved = api(write + "transactions/batch", batch)
        file = saved["attachment_id"]
        assert file and len(saved["created_sync_ids"]) == 2
        status, data = call(
            "GET",
            "/api/v1/attachments/" + file,
            None,
            {"Authorization": "Bearer " + token},
        )
        assert status == 200 and data == png
        rows = api("read/ledgers/book/transactions", method="GET")
        assert len(rows) == 2
        assert all(x["attachments"][0]["cloudFileId"] == file for x in rows)
        trace.append(sorted(x["amount"] for x in rows))
        assert api(write + "transactions/batch", batch)["attachment_id"] is None
        token = api(
            "auth/login",
            dict(
                email="ai@example.org",
                password=password,
                device_id="web",
                client_type="web",
            ),
        )["access_token"]
        trace.append(api(parse, dict(text="lunch", ledger_id="book"))["tx_drafts"])
        assert trace[-1] == parsed["tx_drafts"]
        token = api(
            "profile/pats",
            {"name": "ai-fixture", "scopes": ["mcp:read", "mcp:write"]},
            201,
        )["token"]

        def tool(name, **params):
            code, raw = call(
                "POST",
                "/api/v1/mcp",
                {
                    "jsonrpc": "2.0",
                    "id": 1,
                    "method": "tools/call",
                    "params": {"name": name, "arguments": params},
                },
                {
                    "Authorization": "Bearer " + token,
                    "Content-Type": "application/json",
                    "Accept": "application/json, text/event-stream",
                },
            )
            assert code == 200, (target, name, code)
            result = json.loads(raw)["result"]
            assert not result.get("isError"), (target, name)
            return json.loads(result["content"][0]["text"])

        for result in (
            tool("preview_text_transactions", text="lunch 12", ledger_id="book"),
            tool("parse_receipt", file_id=file),
        ):
            assert result["writes_performed"] is False
            trace.append(result["tx_drafts"])
        created = tool("parse_and_create_from_text", text="mcp-lunch", ledger_id="book")
        assert created["status"] == "created" and created["transaction"]["amount"] == 11
        trace.append(created["parsed"])
    return trace


if __name__ == "__main__":
    with ThreadingHTTPServer(("127.0.0.1", 0), Mock) as mock:
        mock.key = secrets.token_hex(20)
        mock.calls = []
        threading.Thread(target=mock.serve_forever, daemon=True).start()
        try:
            run("G", mock, False)
            expected = run("P", mock)
            mock.calls.clear()
            actual = run("G", mock)
            for i, (a, b) in enumerate(zip(expected, actual, strict=True)):
                assert a == b, (i, a, b)
            print("AI differential passed", len(expected))
        finally:
            mock.shutdown()
