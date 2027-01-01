"""Exercise the same authenticated nonmember requests on disposable services."""

from pathlib import Path
import json
import re
from bench import launch


def shape(v):
    if isinstance(v, dict):
        return {k: shape(val) for k, val in sorted(v.items())}
    if isinstance(v, list):
        return sorted(set(str(shape(x)) for x in v))
    return type(v).__name__


def run(target):
    result = {}
    with launch(target) as (call, _):
        h = {"Content-Type": "application/json"}

        def register(name):
            code, raw = call(
                "POST",
                "/api/v1/auth/register",
                dict(
                    email=name + "@example.org",
                    password="temporary-only",
                    device_id=name,
                ),
                {"Content-Type": "application/json"},
            )
            assert code == 200
            h["Authorization"] = "Bearer " + json.loads(raw)["access_token"]

        register("owner")
        code, _ = call(
            "POST",
            "/api/v1/write/ledgers",
            dict(ledger_id="privatebook", ledger_name="Confidential", currency="CNY"),
            h,
        )
        assert code == 200
        register("visitor")
        for route in Path(__file__).with_name("go_routes.txt").read_text().splitlines():
            method, path = route.split()
            if not (
                "/admin/" in path
                or (
                    method == "GET"
                    and any(
                        s in path
                        for s in ("/ledgers/{", "/attachments/{", "/profile/pats/")
                    )
                )
            ):
                continue
            path = re.sub(r"{ledger[^}]*}", "privatebook", path)
            path = re.sub(r"{[^}]+}", "1", path)
            code, raw = call(
                method, path, {} if method in ("PATCH", "POST") else None, h
            )
            data = json.loads(raw)
            if path == "/api/v1/admin/backups/artifacts":
                assert code == 200
            else:
                assert code in (403, 404, 422), (target, route, code)
                assert data["error"]["request_id"] and "Confidential" not in str(data)
            locations = (
                [(v["loc"], v["type"]) for v in data.get("validation", [])]
                if isinstance(data, dict)
                else []
            )
            result[route] = (
                code,
                shape(data),
                locations,
                data.get("error", {}).get("code") if isinstance(data, dict) else None,
            )
    return result


if __name__ == "__main__":
    a, b = run("P"), run("G")
    assert len(a) >= 55 and a.keys() == b.keys()
    for route in a:
        assert a[route] == b[route], (route, a[route], b[route])
    print("Authenticated boundary checks passed", len(a))
