"""Check paired response fields, negative paths and authorization, not just routing."""

import json
import secrets
from bench import launch
from coverage_matrix import patterns


def fields(value, prefix=""):
    result = set()
    if isinstance(value, dict):
        for k, v in value.items():
            result.add(prefix + k)
            if k != "entity_type_distribution":
                result.update(fields(v, prefix + k + "."))
    if isinstance(value, list):
        for v in value:
            result.update(fields(v, prefix + "[]."))
    return result


def run(target, password):
    with launch(target, admin_password=password) as (call, _):
        shapes = {}

        def api(method, path, data=None, status=200, token=None):
            h = {"Content-Type": "application/json"}
            if token is not None:
                h["Authorization"] = "Bearer " + token
            code, raw = call(method, "/api/v1/" + path, data, h)
            assert code == status, (target, path, code, status)
            value = json.loads(raw) if raw else None
            if path.startswith("admin/") and code < 300:
                name = method + " /api/v1/" + path.split("?")[0]
                route = next(k for k, p in patterns.items() if p.fullmatch(name))
                shapes.setdefault(route, set()).update(fields(value))
            return value

        def login(email, secret, client="web", status=200):
            return api(
                "POST",
                "auth/login",
                dict(
                    email=email,
                    password=secret,
                    client_type=client,
                    device_id="d-" + client + "-" + email.split("@")[0],
                ),
                status,
            )

        admin = "bootstrap@example.org"
        user = "member@example.org"
        admin_session = login(admin, password)
        assert admin_session["user"]["is_admin"]
        token = admin_session["access_token"]

        def op(method, path, body=None, status=200, who=token):
            return api(method, "admin/" + path, body, status, who)

        def get(path, **kw):
            return op("GET", path, **kw)

        users = get("users")
        assert users["total"] == 1
        founder = users["items"][0]
        assert set(founder) == {
            "id",
            "email",
            "is_admin",
            "is_enabled",
            "created_at",
            "display_name",
            "avatar_url",
            "avatar_version",
        }
        op("DELETE", "users/" + founder["id"], status=400)
        op("PATCH", "users/" + founder["id"], dict(is_enabled=False), 400)
        body = dict(email=user, is_admin=True, password="fixture-only")
        created = op("POST", "users", body, 201)
        assert created["is_admin"] is False and created["is_enabled"]
        op("POST", "users", body, 409)
        path = "users/" + created["id"]
        op("PATCH", path, dict(email=admin), 409)
        op("PATCH", "users/missing", dict(is_enabled=False), 404)
        assert not op("PATCH", path, dict(is_admin=True))["is_admin"]
        who = login(user, body["password"])["access_token"]
        for label in ("users", "overview", "logs", "debug/snapshot/no-book"):
            get(label, status=403, who=who)
        get("users", status=403, who=login(admin, password, "app")["access_token"])
        get("users?limit=0", status=422)
        assert get("users?q=member")["total"] == 1
        op(
            "POST",
            path + "/password",
            dict(admin_password="incorrect", new_password="new-secret"),
            401,
        )
        if target == "G":
            pat = api("POST", "profile/pats", dict(name="before reset"), 201, who)
        op(
            "POST",
            path + "/password",
            dict(admin_password=password, new_password="new-secret"),
        )
        if target == "G":
            get("health", who=who, status=401)
            api("POST", "mcp", {}, 401, pat["token"])
        login(user, body["password"], status=401)
        who = login(user, "new-secret")["access_token"]
        assert not op("PATCH", path, dict(is_enabled=False))["is_enabled"]
        if target == "G":
            get("health", who=who, status=401)
        assert get("users?status=disabled")["total"] == 1
        assert op("PATCH", path, dict(is_enabled=True))["is_enabled"]
        who = login(user, "new-secret")["access_token"]
        overview = get("overview")
        assert overview["users_total"] == 2 and overview["users_enabled_total"] == 2
        assert get("health", who=who)["db"] == "connected"
        devices = get("devices?active_within_days=0&online_only=true")
        assert {i["user_id"] for i in devices["items"]} == {
            founder["id"],
            created["id"],
        }
        own = get("devices?user_id=" + founder["id"], who=who)
        assert own["total"] and all(i["user_id"] == created["id"] for i in own["items"])
        assert get("devices/online", who=who)["count"] >= 1
        assert get("sync/errors", who=who) == {"count": 0, "items": []}
        get("devices?active_within_days=-1", status=422)
        get("debug/snapshot/absent", status=404)
        api(
            "POST",
            "write/ledgers",
            dict(ledger_id="sample", ledger_name="test", currency="CNY"),
            token=who,
        )
        info = get("debug/snapshot/sample?recent_changes=1")
        assert info["ledger_id"] == "sample" and info["recent_changes"]["count"] == 1
        get("data-cleanup/scan", who=who, status=403)
        op("POST", "data-cleanup/clean", dict(records=[]), 403, who)
        scan = get("data-cleanup/scan")
        assert scan["total_count"] == 0, scan
        assert op("POST", "data-cleanup/clean", dict(records=[])) == dict(
            success_count=0, failures=[]
        )
        tx = api(
            "POST",
            "write/ledgers/sample/transactions",
            dict(
                base_change_id=0,
                tx_type="expense",
                amount=5,
                happened_at="2025-01-01T00:00:00Z",
                category_id="absent",
                category_name="Legacy",
            ),
            token=who,
        )
        issue = get("data-cleanup/scan")["db_orphans"][0]
        assert issue["type"] == "tx_missing_category" and issue["can_clean"]
        if target == "P":
            result = op("POST", "data-cleanup/clean", dict(records=[issue]))
            assert result["success_count"] == 1
            assert get("data-cleanup/scan")["total_count"] == 0
        else:
            stale = dict(issue, extra=dict(issue["extra"], source_change_id=0))
            result = op("POST", "data-cleanup/clean", dict(records=[stale, issue]))
            assert len(result["failures"]) == 1 and result["success_count"] == 1
            assert get("data-cleanup/scan")["total_count"] == 0
            fixed = api("GET", "read/workspace/transactions", token=who)["items"][0]
            assert (
                fixed["amount"] == 5
                and fixed["category_id"] is None
                and fixed["category_name"] == "Legacy"
            )
            assert fixed["last_change_id"] > tx["new_change_id"]
            assert (
                op("POST", "data-cleanup/clean", dict(records=[issue]))["success_count"]
                == 0
            )
        logs = get("logs?limit=5")
        assert "latest_seq" in logs and len(logs["items"]) <= 5
        if target == "G":
            assert (
                logs["items"]
                and password not in str(logs)
                and "new-secret" not in str(logs)
            )
            assert not get("logs?since_seq=" + str(logs["latest_seq"]))["items"]
            assert get("devices/online", who=who)["count"] == own["total"]

        assert op("DELETE", path)["is_enabled"] is False
        assert get("users?status=all")["total"] == 2
        return shapes


if __name__ == "__main__":
    password = secrets.token_hex(18)
    expected = run("P", password)
    actual = run("G", password)
    assert len(expected) == 14
    for route, keys in expected.items():
        assert not keys - actual[route], (route, keys - actual[route])
    print("Admin differential checks passed")
