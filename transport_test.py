"""Loopback HTTPS and WSS with a disposable trusted test certificate."""

import contextlib, http.client, json, os, secrets, socket, sqlite3, ssl, subprocess, tempfile, time
from pathlib import Path
from websockets.sync.client import connect
from websockets.exceptions import ConnectionClosed


@contextlib.contextmanager
def serve(directory, secret, registration):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    cert = directory / "cert.pem"
    ctx = ssl.create_default_context(cafile=str(cert))
    env = dict(
        os.environ,
        TEST_LOOPBACK="1",
        DATA_DIR=str(directory),
        JWT_SECRET=secret,
        PORT=str(port),
        BC_TLS_CERT=str(cert),
        BC_TLS_KEY=str(directory / "key.pem"),
    )
    env.pop("BC_ALLOW_REGISTRATION", None)
    if registration:
        env["BC_ALLOW_REGISTRATION"] = "1"
    process = subprocess.Popen(["./trial"], env=env)
    try:
        for _ in range(100):
            if process.poll() is not None:
                raise RuntimeError("early exit")
            try:
                with ctx.wrap_socket(
                    socket.create_connection(("127.0.0.1", port), 0.5),
                    server_hostname="127.0.0.1",
                ):
                    break
            except OSError:
                time.sleep(0.03)

        def api(path, token="", body=None, expected=200):
            with contextlib.closing(
                http.client.HTTPSConnection("127.0.0.1", port, timeout=4, context=ctx)
            ) as conn:
                conn.request(
                    "GET" if body is None else "POST",
                    "/api/v1/" + path,
                    json.dumps(body) if body is not None else None,
                    {
                        "Content-Type": "application/json",
                        "Authorization": "Bearer " + token,
                    },
                )
                res = conn.getresponse()
                assert res.status == expected, (path, res.status)
                return json.loads(res.read())

        @contextlib.contextmanager
        def ws(token):
            with connect(
                f"wss://127.0.0.1:{port}/ws?token={token}",
                ssl=ctx,
                proxy=None,
                close_timeout=2,
            ) as client:
                client.send("ping")
                assert json.loads(client.recv(3))["type"] == "pong"
                yield client

        yield api, ws
    finally:
        process.terminate()
        try:
            code = process.wait(8)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
            raise
        assert code == 0, code


def closed(client):
    try:
        client.recv(3)
    except ConnectionClosed:
        return
    raise AssertionError("connection not terminated")


def run(d):
    subprocess.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-days",
            "1",
            "-subj",
            "/CN=localhost",
            "-addext",
            "subjectAltName=IP:127.0.0.1",
            "-keyout",
            d / "key.pem",
            "-out",
            d / "cert.pem",
        ],
        check=True,
        stderr=subprocess.PIPE,
    )
    secret = secrets.token_hex(48)
    creds = dict(email="test@example.org", password="Test-only-123", device_id="phone")
    with contextlib.ExitStack() as stack:
        with serve(d, secret, True) as (api, ws):
            login = api("auth/register", body=creds)
            token = login["access_token"]
            api(
                "write/ledgers",
                token,
                dict(ledger_id="home", ledger_name="Home", currency="CNY"),
            )

            def write(i):
                api(
                    "write/ledgers/home/transactions",
                    token,
                    dict(
                        amount=i, tx_type="expense", happened_at="2026-01-02T00:00:00Z"
                    ),
                )

            with ws(token) as client:
                write(1)
                frame = json.loads(client.recv(3))
                assert frame["type"] == "sync_change"
            write(2)
            write(3)
            pending = stack.enter_context(ws(token))
            delta = api("sync/pull?since=" + str(frame["serverCursor"]), token)
            assert [r["payload"]["amount"] for r in delta["changes"]] == [2, 3]
        closed(pending)
    with contextlib.closing(sqlite3.connect(d / "beecount.sqlite")) as db:
        assert db.execute("select last_seen_at>created_at from devices").fetchone() == (
            1,
        )
    with serve(d, secret, False) as (api, ws):
        api("auth/register", body=creds, expected=403)
        assert api("read/ledgers/home/stats", token)["transaction_count"] == 3
        with ws(token) as client:
            api("auth/logout", token, dict(refresh_token=login["refresh_token"]))
            closed(client)
        api("profile/me", token, expected=401)
    print(
        "PASS HTTPS/WSS, offline catchup, SIGTERM flush, restart, closed signup and logout"
    )


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as td:
        run(Path(td))
