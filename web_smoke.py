"""Exercise an externally built official Web app against an isolated Go instance."""

import json
import os
from pathlib import Path
import secrets
import subprocess

from bench import launch


def main():
    dist = Path(os.environ["BC_WEB_DIST"]).resolve(strict=True)
    assert (dist / "index.html").is_file()
    password = secrets.token_hex(16)
    with launch("G", admin_password=password) as (call, _):
        headers = {"Content-Type": "application/json"}
        status, raw = call(
            "POST",
            "/api/v1/auth/login",
            dict(email="bootstrap@example.org", password=password, device_id="seed"),
            headers,
        )
        assert status == 200
        headers["Authorization"] = "Bearer " + json.loads(raw)["access_token"]
        status, _ = call(
            "POST",
            "/api/v1/write/ledgers",
            dict(ledger_id="book", ledger_name="Fixture", currency="CNY"),
            headers,
        )
        assert status == 200
        subprocess.run(
            ["node", "--input-type=module", "-", str(call.port), str(dist)],
            cwd=os.environ["BC_PLAYWRIGHT_ROOT"],
            env=dict(os.environ, FIXTURE_PASS=password),
            input=Path(__file__).with_suffix(".mjs").read_bytes(),
            check=True,
        )


if __name__ == "__main__":
    main()
