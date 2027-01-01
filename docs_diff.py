"""Synthetic bilingual indexes and local HTTP fixtures only."""

import json
import secrets
import sqlite3
import struct
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from bench import launch


def index(lang):
    db = sqlite3.connect(":memory:")
    try:
        db.execute("CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT)")
        db.executemany(
            "INSERT INTO meta VALUES(?,?)",
            [
                ("embedding_model", "fixture"),
                ("dim", "2"),
                ("build_time", "2025-01-01"),
            ],
        )
        db.execute(
            "CREATE TABLE chunks(id INTEGER PRIMARY KEY,content TEXT,doc_path TEXT,doc_title TEXT,section TEXT,url TEXT,vector BLOB)"
        )
        for i in range(1, 7):
            db.execute(
                "INSERT INTO chunks VALUES(?,?,?,?,?,?,?)",
                (
                    i,
                    f"{lang} passage {i}",
                    f"/{lang}/{i}",
                    lang,
                    "overview",
                    f"https://docs.example.org/{lang}/{i}",
                    struct.pack("<ff", 1, i),
                ),
            )
        db.commit()
        return db.serialize()
    finally:
        db.close()


class Fake(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, b, mime="application/json", code=200):
        self.send_response(code)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def do_POST(self):
        self.server.calls.append(self.path)
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.path == "/v1/embeddings":
            assert self.headers["Authorization"] == "Bearer " + self.server.embed
            assert payload == {"model": "fixture", "input": "how to sync?"}
            if self.server.fail == "embed":
                return self.reply(b"{}", code=503)
            return self.reply(b'{"data":[{"embedding":[1,0]}]}')
        assert self.path == "/v1/chat/completions"
        assert self.headers["Authorization"] == "Bearer " + self.server.chat
        assert payload["model"] == "local" and payload["stream"]
        text = json.dumps(payload["messages"])
        assert (
            "how to sync?" in text and "passage 1" in text and "passage 5" not in text
        )
        assert self.server.embed not in text and self.server.chat not in text
        if self.server.fail == "chat":
            return self.reply(b"{}", code=503)
        events = [
            json.dumps(dict(choices=[dict(delta=dict(content=t))]))
            for t in ["hello", " world"]
        ]
        self.reply(
            "".join("data: " + t + "\n\n" for t in events + ["[DONE]"]).encode(),
            "text/event-stream",
        )

    def do_GET(self):
        assert not self.headers.get("Authorization")
        self.server.calls.append(self.path)
        name = self.path.rsplit("/", 1)[-1]
        data = self.server.files[name]
        self.reply(data, "application/octet-stream")


def run(target, mock, enabled):
    base = f"http://127.0.0.1:{mock.server_port}/v1"
    mock.files = {
        "docs-index.hash": b"v1",
        **{f"docs-index.{l}.sqlite": index(l) for l in ("zh", "en")},
    }
    mock.calls = []
    mock.fail = ""
    trace = []
    pw = secrets.token_hex(16)
    with launch(
        target,
        admin_password=pw,
        ai_base=base,
        docs_key=mock.embed if enabled else None,
    ) as (call, _):
        token = ""

        def api(path, body=None, expect=200, method=None):
            h = {"Content-Type": "application/json"}
            if token:
                h["Authorization"] = "Bearer " + token
            code, raw = call(
                method or ("GET" if body is None else "POST"),
                "/api/v1/" + path,
                body,
                h,
            )
            assert code == expect, (target, path, code, expect)
            if path == "ai/ask" and code == 200:
                return [
                    json.loads(line[5:])
                    for line in raw.splitlines()
                    if line.startswith(b"data:")
                ]
            return json.loads(raw)

        def login(user):
            return api(
                "auth/login",
                dict(
                    email=user + "@example.org",
                    password=pw,
                    device_id=user + "-web",
                    client_type="web",
                ),
            )["access_token"]

        admin = "admin/rag/status"
        status = "ai/docs-index/status"
        refresh = "admin/rag/refresh"
        api(status, expect=401)
        token = login("bootstrap")
        ask = "ai/ask"
        body = dict(query="how to sync?")
        if not enabled:
            assert api(ask, body, 503)["error_code"] == "AI_DISABLED"
            for path in (status, admin):
                assert api(path + "?check_latest=true")["source"] == "disabled"
            assert api(refresh, {}, 503)["error_code"] == "AI_DISABLED"
            assert not mock.calls
            return

        def observe(value):
            row = dict(value)
            for k in ["last_checked_at", "last_updated_at", "last_error"]:
                row[k] = bool(row[k])
            if not row["corpus_hash"]:
                assert row["source"] in ("bundled-image", "empty")
                row["source"] = "empty"
            trace.append(row)
            return value

        api(ask, dict(query=""), 422)
        api(ask, dict(**body, locale="fr"), 422)

        def failure(status, code):
            assert api(ask, body, status)["error_code"] == code
            trace.append((status, code))

        failure(400, "AI_NO_CHAT_PROVIDER")
        cfg = dict(
            providers=[
                dict(id="fixture", baseUrl=base, apiKey=mock.chat, textModel="local")
            ],
            binding=dict(textProviderId="fixture"),
        )
        api("profile/me", dict(ai_config=cfg), method="PATCH")
        failure(503, "AI_DOCS_INDEX_EMPTY")
        assert not observe(api(status))["corpus_hash"]
        assert not mock.calls
        assert observe(api(admin + "?check_latest=true"))["is_latest"] is False
        assert mock.calls == ["/v1/docs/docs-index.hash"]
        token = api(
            "auth/register",
            dict(email="reader@example.org", password=pw, device_id="phone"),
        )["access_token"]
        api(admin, expect=403)
        observe(api(status))
        token = login("reader")
        api(refresh, {}, 403)
        observe(api(admin))
        token = login("bootstrap")
        assert observe(api(refresh, {}))["corpus_hash"] == "v1"
        assert observe(api(status))["languages"]["en"]["chunk_count"] == 6
        before = len(mock.calls)
        observe(api(refresh, {}))
        assert mock.calls[before:] == ["/v1/docs/docs-index.hash"]
        mock.files["docs-index.hash"] = b"v2"
        mock.files["docs-index.en.sqlite"] = b"broken"
        bad = observe(api(refresh, {}))
        assert bad["last_error"] and bad["corpus_hash"] == "v1" and not bad["is_latest"]
        assert observe(api(status))["languages"]["zh"]["chunk_count"] == 6
        for locale in ["en", "zh", "zh-TW"]:
            events = api(ask, dict(**body, locale=locale))
            assert [e["type"] for e in events] == [
                "chunk",
                "chunk",
                "sources",
                "done",
            ], events
            assert len(events[2]["items"]) == 4
            trace.append(events)
        mock.fail = "chat"
        events = api(ask, body)
        assert (
            len(events) == 1
            and events[0]["type"] == "error"
            and events[0]["error_code"] == "AI_PROVIDER_ERROR"
        )
        trace.append(sorted(events[0]))
        mock.fail = "embed"
        # Python only handles absent credentials. Go also maps upstream failures.
        if target == "P":
            api(ask, body, 500)
        else:
            assert api(ask, body, 503)["error_code"] == "AI_EMBEDDING_UNAVAILABLE"
    return trace


if __name__ == "__main__":
    with ThreadingHTTPServer(("127.0.0.1", 0), Fake) as mock:
        mock.embed = secrets.token_hex(16)
        mock.chat = secrets.token_hex(16)
        threading.Thread(target=mock.serve_forever, daemon=True).start()
        try:
            run("G", mock, False)
            expected = run("P", mock, True)
            actual = run("G", mock, True)
            for i, (a, b) in enumerate(zip(expected, actual, strict=True)):
                assert a == b, (i, a, b)
            print("Docs differential passed", len(actual))
        finally:
            mock.shutdown()
