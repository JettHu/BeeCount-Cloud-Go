"""HTTP replay of BeeCount 4.3.1 provider calls, using two isolated accounts."""

from bench import launch
import json
import secrets


def run(target):
    with launch(target) as (call, _):

        def api(path, body=None, session=None, method=None, status=200):
            headers = {"Content-Type": "application/json"}
            if session:
                headers["Authorization"] = "Bearer " + session["access_token"]
                headers["X-Device-ID"] = session["device_id"]
            n, b = call(
                method or ("POST" if body is not None else "GET"),
                "/api/v1/" + path,
                body,
                headers,
            )
            assert n == status, (path, n)
            return json.loads(b) if b else None

        assert api("version")["min_app_version"] == "4.0.0"

        def auth(name, device):
            a = api(
                "auth/register",
                dict(
                    email=name + "@example.org",
                    password=secrets.token_urlsafe(24),
                    device_id="dev_" + device * 32,
                    device_name="iPhone",
                    platform="ios",
                    os_version="17.0",
                    app_version="4.3.1",
                    device_model="iPhone15,2",
                ),
            )
            for obj, key in [
                (a, "access_token"),
                (a, "refresh_token"),
                (a, "device_id"),
                (a["user"], "id"),
            ]:
                assert isinstance(obj[key], str) and obj[key]
            assert (
                a["expires_in"] > 0
                and api("profile/me", session=a)["user_id"] == a["user"]["id"]
            )
            return a

        first = auth("owner", "a")
        owner = api("auth/refresh", {"refresh_token": first["refresh_token"]})
        assert (
            owner["refresh_token"] != first["refresh_token"]
            and owner["device_id"] == first["device_id"]
        )
        member = auth("member", "b")

        def push(session, kind, key, payload, stamp, results=True):
            body = dict(
                device_id=session["device_id"],
                changes=[
                    dict(
                        ledger_id="home",
                        entity_type=kind,
                        entity_sync_id=key,
                        action="upsert",
                        updated_at=stamp,
                        payload=payload,
                    )
                ],
            )
            if results:
                body["return_results"] = True
            result = api("sync/push", body, session)
            assert result["accepted"] == 1 and result["rejected"] == 0, result
            if results:
                assert result["results"][0]["status"] == "accepted"
            return result["server_cursor"]

        def full(session):
            snap = api("sync/full?ledger_id=home", session=session)["snapshot"]
            return json.loads(snap["payload"]["content"]) if snap else None

        push(
            owner,
            "ledger",
            "home",
            dict(ledgerName="家庭", currency="CNY", monthStartDay=1),
            "2025-01-01T00:00:00Z",
        )
        invite = api(
            "ledgers/home/invites",
            dict(role="editor", expires_in_hours=24),
            owner,
            status=201,
        )
        code = invite["code"]
        assert len(code) == 6 and invite["formatted_code"].replace(" ", "") == code
        for action in ("preview", "accept"):
            result = api(
                "invites/" + code + "/" + action, session=member, method="POST"
            )
            assert result["ledger_external_id"] == "home"
        assert result["member_count"] == 2
        assert len(api("ledgers/home/members", session=member)) == 2
        books = api("sync/ledgers", session=member)
        print(
            target, "member ledger roles", [(b["ledger_id"], b["role"]) for b in books]
        )
        assert result["role"] == "editor"
        if target == "P":
            role = next(b["role"] for b in books if b["ledger_id"] == "home")
            assert role in ("owner", "editor")
            if role != "editor":
                print("KNOWN: official ledger list reports owner for an editor")
        if target == "G":
            assert any(
                b["ledger_id"] == "home" and b["role"] == "editor" for b in books
            )
        for i, (person, amount, at) in enumerate(
            [
                (owner, 30, "2025-01-31T15:59:59Z"),
                (member, 8.5, "2025-01-31T16:00:00Z"),
                (owner, 7, "2025-02-01T01:00:00Z"),
            ]
        ):
            push(
                person,
                "transaction",
                "tx" + str(i),
                dict(type="expense", amount=amount, happenedAt=at),
                f"2025-02-0{i + 1}T00:00:00Z",
            )
        stats = api(
            "ledgers/home/member-stats?scope=month&period=2025-02&tz_offset_minutes=480",
            session=owner,
        )
        totals = {m["email"]: m["expense_total"] for m in stats["items"]}
        assert totals == {"owner@example.org": 7, "member@example.org": 8.5}, totals
        restored = api(
            "sync/pull?since=0&restore_device_id=" + member["device_id"], session=member
        )
        assert len(restored["changes"]) == 4
        assert full(member)["count"] == 3
        api(
            "ledgers/home/members/" + member["user"]["id"],
            session=owner,
            method="DELETE",
            status=204,
        )
        assert full(member) is None
        api("auth/logout", {"refresh_token": member["refresh_token"]}, member)
        print(target, "two-account workflow passed", totals)

    with launch(target) as (call, _):
        owner = auth("snapshot", "c")
        book = dict(
            ledgerName="家庭",
            currency="CNY",
            ledgerSyncId="home",
            items=[
                dict(
                    syncId="one",
                    type="expense",
                    amount=11,
                    happenedAt="2025-01-01T10:00:00Z",
                )
            ],
            count=1,
        )
        push(
            owner,
            "ledger_snapshot",
            "home",
            dict(content=json.dumps(book), metadata={}),
            "2025-01-02T00:00:00Z",
            False,
        )
        restored = full(owner)
        print(target, "snapshot round trip", restored["ledgerName"], restored["count"])
        if target == "G":
            assert (
                restored["ledgerName"] == "家庭"
                and restored["items"][0]["amount"] == 11
            )
        elif restored["count"] == 0 and restored["ledgerName"] == "home":
            print("KNOWN: official full rebuild lost snapshot-only item")
        else:
            assert (
                restored["ledgerName"] == "家庭"
                and restored["items"][0]["amount"] == 11
            )
    return totals


assert run("G") == run("P")
