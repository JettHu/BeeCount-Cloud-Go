"""Black-box local comparison. Keep all cursors, conflict winners and payload data."""

import json
from datetime import datetime, timezone
from itertools import groupby

from bench import launch


def run(version):
    out = {}
    with launch(version) as (call, _):
        h = {"Content-Type": "application/json"}
        actors = {}

        def api(path, data=None, name=None, method=None):
            n, b = call(
                method or ("GET" if data is None else "POST"),
                "/api/v1/" + path,
                data,
                h,
            )
            try:
                r = json.loads(b)
            except ValueError:
                r = b.decode()
            if name:
                assert name not in out
                clean = json.dumps(r, ensure_ascii=False)
                for uid, alias in actors.items():
                    clean = clean.replace(uid, alias)
                copy = json.loads(clean)
                if isinstance(copy, dict):
                    if "server_timestamp" in copy:
                        copy["server_timestamp"] = "<server>"
                    if copy.get("snapshot"):
                        snap = copy["snapshot"]
                        snap["updated_at"] = "<server>"
                        snap["payload"]["content"] = json.loads(
                            snap["payload"]["content"]
                        )
                    for c in copy.get("changes", []):
                        if c["entity_type"] == "ledger":
                            c["updated_at"] = "<server>"
                out[name] = [n, copy]
            else:
                assert n < 300, (path, n)
            return r

        def login(name, device, register=True):
            cred = {
                "email": name + "@example.org",
                "password": "temporary-comparison",
                "device_id": device,
                "platform": "ios",
                "client_type": "app",
                "device_name": device,
            }
            h.clear()
            h["Content-Type"] = "application/json"
            a = api("auth/register" if register else "auth/login", cred)
            actors[a["user"]["id"]] = name
            h.update(
                Authorization="Bearer " + a["access_token"], **{"X-Device-ID": device}
            )
            return a["user"]["id"]

        login("owner", "d1")
        api(
            "write/ledgers",
            {"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"},
            "create",
        )

        def tx(op, t="2026-01-01T12:00:00Z", **kw):
            d = {
                "ledger_id": "family",
                "entity_type": "transaction",
                "action": "upsert",
                "entity_sync_id": "T",
                "payload": {
                    "type": "expense",
                    "amount": 12,
                    "happenedAt": "2026-01-01T12:00:00Z",
                    "note": "午餐",
                },
                "updated_at": t,
            }
            if op:
                d.update(operation_id=op)
            return {**d, **kw}

        def push(name, *cs):
            return api(
                "sync/push",
                {"device_id": h["X-Device-ID"], "changes": cs, "return_results": True},
                name,
            )

        def pull(name, q):
            return api("sync/pull?" + q, name=name)

        def full(name):
            return api("sync/full?ledger_id=family", name=name)

        first = tx("first")
        push("add", first)
        push(
            "patch",
            tx(
                "patch",
                changed_fields=["amount"],
                payload={"amount": 18, "note": "obsolete"},
            ),
        )
        push(
            "mixed",
            first,
            tx("old", "2025-01-01T00:00:00Z"),
            tx("another", entity_sync_id="U"),
            tx("bad", ledger_id=None),
        )
        push("wrong-id", tx("first", entity_sync_id="U"))
        full("edited")
        pull("cold", "since=0&device_id=d1&limit=2")
        pull("resume", "since=2&restore_device_id=d1")
        pull("incremental", "since=1&device_id=d1")
        tomb = push("delete", tx("del", action="delete", payload={}))["results"][0][
            "change_id"
        ]
        full("deleted")
        push("late-replay", first)
        push("offline-edit", tx("E", "2026-01-02T00:00:00Z"))
        push("wrong-restore", tx("F", restore_after_change_id=1))
        push(
            "restore", tx("G", restore_after_change_id=tomb, changed_fields=["amount"])
        )
        full("restored")
        pull("all", "since=0")
        api("sync/ledgers", name="ledger-list")
        login("owner", "d2", False)
        win = push("tie-win", tx(None))
        duplicate = push(
            "same-ms-no-op-id",
            tx(
                None,
                payload={
                    "amount": 999,
                    "type": "expense",
                    "happenedAt": "2026-01-01T12:00:00Z",
                },
            ),
        )
        assert win["results"][0]["change_id"] == duplicate["results"][0]["change_id"]
        state = full("same-ms-state")
        items = json.loads(state["snapshot"]["payload"]["content"])["items"]
        assert next(i for i in items if i["syncId"] == "T")["amount"] == 12
        login("owner", "d1", False)
        push("tie-lose", tx(None))
        push(
            "tag",
            {
                "entity_type": "tag",
                "entity_sync_id": "z",
                "action": "upsert",
                "scope": "user",
                "payload": {"name": "family"},
                "updated_at": "2026-01-01T00:00:00Z",
            },
        )
        pull("global", "since=6")
        full("global-full")
        code = api(
            "ledgers/family/invites", {"role": "editor", "expires_in_hours": 24}
        )["code"]
        member = login("member", "m1")
        api("invites/" + code + "/accept", {})
        push("family-write", tx("member", entity_sync_id="M", t="2026-01-03T00:00:00Z"))
        pull("family-increment", "since=6")
        full("family-full")
        login("owner", "d1", False)
        pull("owner-increment", "since=6&device_id=d1")
        # Replay an acknowledged edit after a simulated lost response and device reconnect.
        patch = tx(
            "lost-ack",
            entity_sync_id="M",
            t="2026-01-04T00:00:00Z",
            changed_fields=["amount"],
            payload={"amount": 21},
        )
        original = push("lost-ack", patch)
        login("owner", "d1", False)
        again = push("reconnect-repeat", patch)
        assert original["results"][0]["change_id"] == again["results"][0]["change_id"]
        push("reconnect-mismatch", dict(patch, action="delete"))
        login("member", "m1", False)
        push(
            "delayed-edit", tx("delayed", entity_sync_id="M", t="2026-01-03T12:00:00Z")
        )
        gone = push(
            "member-delete",
            tx(
                "member-del",
                entity_sync_id="M",
                action="delete",
                payload={},
                t="2026-01-05T00:00:00Z",
            ),
        )["results"][0]["change_id"]
        login("owner", "d1", False)
        push("after-delete-retry", patch)
        push(
            "stale-restore",
            tx(
                "stale",
                entity_sync_id="M",
                restore_after_change_id=gone - 1,
                t="2026-01-06T00:00:00Z",
            ),
        )
        full("still-deleted")
        restored = tx(
            "recovered",
            entity_sync_id="M",
            restore_after_change_id=gone,
            t="2026-01-06T00:00:00Z",
        )
        push("exact-restore", restored)
        push("replay-restored", restored)
        full("recovered")
        pull(
            "resume-after-tombstone",
            "since=" + str(gone) + "&restore_device_id=d1&limit=1",
        )
        api("ledgers/family/members/" + member, method="DELETE")
        login("member", "m1", False)
        pull("revoked", "since=0")
        full("revoked-full")
        # Rejoin with a fresh editor invitation and check history and pagination.
        login("owner", "d1", False)
        invite = api(
            "ledgers/family/invites", {"role": "editor", "expires_in_hours": 24}
        )
        login("member", "m1", False)
        api("invites/" + invite["code"] + "/accept", {})
        before = full("rejoined-full")
        pull("rejoined-page", "since=0&limit=1")
        assert (
            "forbidden" not in full("rejoined-after")["snapshot"]["payload"]["content"]
        )
        assert before["snapshot"]["payload"]["content"]
        login("owner", "d1", False)
        rich = tx(
            "rich",
            entity_sync_id="rich",
            payload=dict(
                type="expense",
                amount=23.45,
                happenedAt="2026-02-01T02:01:00Z",
                note="家庭 🎂",
                excludeFromStats=True,
                excludeFromBudget=False,
                categoryName="餐饮",
                currencyCode="USD",
                nativeAmount=3.25,
            ),
        )
        ack = push("rich-transaction", rich)
        pos = ack["results"][0]["change_id"]
        push("rich-repeat", rich)
        login("member", "m1", False)
        pull("rejoined-rich-delta", f"since={pos - 1}&limit=1")
        pull("rejoined-end", f"since={pos}&limit=1")
        snapshot = full("rejoined-rich-snapshot")
        rows = json.loads(snapshot["snapshot"]["payload"]["content"])["items"]
        (item,) = [v for v in rows if v["syncId"] == "rich"]
        assert item["amount"] == 23.45 and item["excludeFromStats"] is True
        assert item["note"] == "家庭 🎂"
        login("owner", "d1", False)
        api("ledgers/family/members/" + member, method="DELETE")
        login("member", "m1", False)
        attempt = api(
            "sync/push",
            {
                "device_id": "m1",
                "changes": [tx("removed", entity_sync_id="offline-only")],
                "return_results": True,
            },
            name="removed-attempt",
        )
        status = out["removed-attempt"][0]
        detached = api("sync/full?ledger_id=family")["snapshot"]
        if version == "P":
            assert status == 200 and attempt["results"][0]["status"] == "accepted"
            assert [
                v["syncId"] for v in json.loads(detached["payload"]["content"])["items"]
            ] == ["offline-only"]
        else:
            assert status == 403 and detached is None, (status, attempt)
        login("owner", "d1", False)
        original = full("owner-after-revocation")
        assert "offline-only" not in original["snapshot"]["payload"]["content"]
    return out


def canonical_time(value):
    stamp = datetime.fromisoformat(value)
    return stamp if stamp.tzinfo else stamp.replace(tzinfo=timezone.utc)


def order_ties(items):
    # Only reorder contiguous ties on both SQL ordering keys.
    return [
        row
        for _, group in groupby(items, lambda x: (x["happenedAt"], x.get("txIndex")))
        for row in sorted(group, key=lambda x: x["syncId"])
    ]


def diff(a, b, path=""):
    if (
        path.endswith(".updated_at")
        and isinstance(a, str)
        and isinstance(b, str)
        and a != b
    ):
        if canonical_time(a) == canonical_time(b):
            return
    if path.endswith(".snapshot.payload.content.items"):
        a, b = order_ties(a), order_ties(b)
    if isinstance(a, dict) and isinstance(b, dict):
        for k in sorted(set(a) | set(b)):
            if k in a and k in b:
                yield from diff(a[k], b[k], path + "." + k)
            else:
                yield (
                    path
                    + "."
                    + k
                    + " missing in "
                    + ("Go" if k not in b else "official")
                )
    elif isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            yield f"{path} lengths {len(a)} vs {len(b)}"
        for i, (x, y) in enumerate(zip(a, b)):
            yield from diff(x, y, path + str(i))
    elif a != b or isinstance(a, bool) != isinstance(b, bool):
        yield f"{path} {str(a)[:68]} vs {str(b)[:68]}"


if __name__ == "__main__":
    official = run("P")
    go = run("G")
    assert official.keys() == go.keys()
    errors = known = 0
    for name, a in official.items():
        differences = list(diff(a, go[name]))
        if name == "removed-attempt":
            # Independently asserted above including full snapshot isolation.
            print(
                name,
                "KNOWN: official creates a private ledger; Go rejects the revoked writer",
            )
            known += 1
            continue
        if name in {"lost-ack", "reconnect-repeat", "delayed-edit"}:
            winner = go[name][1]["results"][0]["winner"]["payload"]
            assert winner["createdByUserId"] == "member"
            assert winner["updatedByUserId"] == "owner"
            if differences == [
                "1.results0.winner.payload.updatedByUserId member vs owner"
            ]:
                print(name, "KNOWN: official partial edit retains previous editor")
                known += 1
                continue
        if a != go[name] and not differences:
            print(name, "normalized UTC/tied ordering")
        if differences:
            errors += 1
        print(name, "OK" if not differences else " | ".join(differences[:5]))
    print(
        len(official) - errors - known,
        "matched,",
        known,
        "known differences,",
        errors,
        "unexpected",
    )
    assert not errors
