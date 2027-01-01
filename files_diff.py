"""Exercise attachments and imports against disposable databases."""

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

        def upload(path, field, filename, kind, data):
            body = (
                f'--fixture\r\nContent-Disposition: form-data; name="{field}"\r\n\r\nbook\r\n--fixture\r\nContent-Disposition: form-data; name="file"; filename="{filename}"\r\nContent-Type: {kind}\r\n\r\n'.encode()
                + data
                + b"\r\n--fixture--\r\n"
            )
            code, raw = call(
                "POST",
                "/api/v1/" + path,
                body,
                headers | {"Content-Type": "multipart/form-data; boundary=fixture"},
            )
            assert code == 200, (code, raw[:500])
            return json.loads(raw)

        import zlib, struct

        def chunk(tag, b):
            return (
                struct.pack(">I", len(b))
                + tag
                + b
                + struct.pack(">I", zlib.crc32(tag + b))
            )

        png = (
            b"\x89PNG\r\n\x1a\n"
            + chunk(b"IHDR", struct.pack(">IIBBBBB", 900, 450, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(bytes(2701 * 450)))
            + chunk(b"IEND", b"")
        )
        file = upload("attachments/upload", "ledger_id", "test.png", "image/png", png)
        path = "/api/v1/attachments/" + file["file_id"] + "/thumbnail"
        code, raw = call("GET", path, None, headers)
        assert (
            code == 200
            and raw.startswith(b"\xff\xd8")
            and b"\x08\x01\x40\x02\x80" in raw
        ), (code, raw[:80])
        owner = headers.copy()
        login("other@example.org", "other")
        assert call("GET", path, None, headers)[0] in (403, 404)
        headers.update(owner)

        data = "日期,类型,金额,分类,备注\n2026-01-01 12:00:00,支出,12.50,餐饮,午餐\n".encode()

        def stage():
            return upload(
                "import/upload", "target_ledger_id", "test.csv", "text/csv", data
            )

        stage1 = stage()
        assert stage1["stats"]["total_rows"] == 1
        root = "import/" + stage1["import_token"]
        mapping = dict(
            happened_at="日期",
            tx_type="类型",
            amount="金额",
            category_name="分类",
            note="备注",
        )
        preview = api(root + "/preview", dict(mapping=mapping))
        assert (
            preview["stats"]["total_signed_amount"] == "-12.50"
            and preview["sample_transactions"][0]["category_name"] == "餐饮"
        )
        code, stream = call("POST", "/api/v1/" + root + "/execute", {}, headers)
        assert code == 200 and b"event: complete" in stream, stream
        done = json.loads(stream.split(b"event: complete\ndata: ")[1].splitlines()[0])
        assert done["created_tx_count"] == 1 and done["new_change_id"] > 1
        api(root + "/execute", {}, status=410)
        again = stage()
        path = "import/" + again["import_token"]
        if target == "G":
            assert again["stats"]["skipped_dedup"] == 1
            login("third@example.org", "third")
            api(path + "/preview", {}, status=410)
            headers.update(owner)
        assert api(path, method="DELETE")["cancelled"]
        api(path + "/preview", {}, status=410)
        if target == "G":
            data = data.replace(b"12.50", b"45.00") + b"bad,expense,0,,test\n"
            failed = stage()
            assert failed["stats"]["parse_errors_total"] == 1
            code, stream = call(
                "POST",
                "/api/v1/import/" + failed["import_token"] + "/execute",
                {},
                headers,
            )
            assert code == 200 and b"event: error" in stream
            assert stage()["stats"]["skipped_dedup"] == 0


if __name__ == "__main__":
    for target in ("P", "G"):
        run(target)
