"""Compare the REST write subset and decoded snapshot with the local official build."""

import json

from bench import launch


def scenario(version):
    with launch(version) as (call, _):
        headers = {"Content-Type": "application/json"}

        def api(route, payload=None):
            status, data = call(
                "GET" if payload is None else "POST",
                "/api/v1/" + route,
                payload,
                headers,
            )
            assert status == 200, (route, status)
            return json.loads(data)

        credentials = {
            "email": "compare@example.com",
            "password": "temporary-comparison",
            "device_id": "cmp-device",
            "device_name": "demo",
            "platform": "web",
            "client_type": "web",
        }
        auth = api("auth/register", credentials)
        login = api("auth/login", credentials)
        headers.update(
            {
                "Authorization": "Bearer " + login["access_token"],
                "X-Device-ID": login["device_id"],
            }
        )
        record = api(
            "write/ledgers",
            {"ledger_id": "family", "ledger_name": "家庭", "currency": "CNY"},
        )
        changes = [record]
        for i, kind in enumerate(["expense", "income", "expense"]):
            record = api(
                "write/ledgers/family/transactions",
                {
                    "base_change_id": record["new_change_id"],
                    "tx_type": kind,
                    "amount": 13.51 + i,
                    "happened_at": f"2026-01-0{i + 1}T03:04:05Z",
                    "note": f"家庭 {i}",
                },
            )
            changes.append(record)
        snap = api("sync/full?ledger_id=family")
        for change in changes:
            del change["server_timestamp"]
            if change["entity_id"] != "family":
                change["entity_id"] = "<transaction>"
        del snap["snapshot"]["updated_at"]
        body = json.loads(snap["snapshot"]["payload"]["content"])
        for item in body["items"]:
            assert item["createdByUserId"] == auth["user"]["id"]
            del item["createdByUserId"], item["syncId"]
        body["items"].sort(key=lambda x: x["note"])
        snap["snapshot"]["payload"]["content"] = body
        return changes, snap


if __name__ == "__main__":
    go, official = scenario("G"), scenario("P")
    for label, a, b in zip(["writes", "snapshot"], go, official):
        print(label, a == b)
        if a != b:
            print(a, b)
    assert go == official
