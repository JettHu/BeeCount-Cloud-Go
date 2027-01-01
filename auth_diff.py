"""Check missing credentials against both isolated apps, without sending user data."""

import json
import re
from pathlib import Path

from bench import launch

PUBLIC = {
    "GET /healthz",
    "GET /api/v1/profile/avatar/{user_id}",
    "GET /ready",
    "GET /metrics",
    "GET /api/v1/version",
    "GET /api/v1/web-config",
    "POST /api/v1/auth/login",
    "POST /api/v1/auth/register",
    "POST /api/v1/auth/refresh",
    "POST /api/v1/auth/2fa/verify",
}


def run(target):
    routes = set(
        json.loads(Path(__file__).with_name("official_contract.json").read_text())[
            "routes"
        ]
    )
    assert PUBLIC <= routes
    responses = {}
    with launch(target) as (call, _):
        status, _ = call("GET", "/api/v1/profile/avatar/missing", None, {})
        assert status == (404 if target == "P" else 401)
        for route in sorted(routes - PUBLIC):
            method, path = route.split()
            status, raw = call(method, re.sub(r"{[^}]+}", "1", path), None, {})
            assert status == 401, (target, route, status)
            data = json.loads(raw)
            assert isinstance(data["detail"], str) and data["error"]["request_id"]
            responses[route] = (
                status,
                sorted(data),
                sorted(data["error"]),
                data["error"]["code"],
            )
    return responses


if __name__ == "__main__":
    a, b = run("P"), run("G")
    assert a == b, [(k, a[k], b[k]) for k in a if a[k] != b[k]][:2]
    print("Missing credentials differential passed", len(a))
