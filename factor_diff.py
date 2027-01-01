"""Compare disposable two-factor lifecycles. Do not print credentials."""

import json
import time
import pyotp
from bench import launch


def run(target):
    with launch(target) as (call, _):

        def api(route, token=None, data=None):
            headers = {"Content-Type": "application/json"}
            if token:
                headers["Authorization"] = "Bearer " + token
            code, raw = call(
                "POST" if data is not None else "GET",
                "/api/v1/auth/" + route,
                data,
                headers,
            )
            assert code == 200, (target, route, code)
            return json.loads(raw)

        credentials = dict(
            email="factor@example.org", password="temporary-only", device_id="test"
        )
        token = api("register", data=credentials)["access_token"]
        setup = api("2fa/setup", token, {})
        assert (
            setup["qr_code_uri"].startswith("otpauth://totp/")
            and setup["expires_in"] == 300
        )
        otp = pyotp.TOTP(setup["secret"])
        # Exercise adjacent accepted steps, without replaying a one-time code.
        if time.time() % 30 > 27:
            time.sleep(3)
        anchor = int(time.time())
        result = api("2fa/confirm", token, dict(code=otp.at(anchor - 30)))
        assert result["enabled"] and len(result["recovery_codes"]) == 10
        assert api("2fa/status", token)["enabled"]
        challenge = api("login", data=credentials)
        assert challenge["requires_2fa"] and not challenge.get("access_token")
        verified = api(
            "2fa/verify",
            data=dict(
                challenge_token=challenge["challenge_token"],
                method="recovery_code",
                code=result["recovery_codes"][0],
                device_id="test",
            ),
        )
        assert not verified["requires_2fa"]
        token = verified["access_token"]
        regenerated = api(
            "2fa/recovery-codes/regenerate", token, dict(code=otp.at(anchor))
        )
        assert len(regenerated["recovery_codes"]) == 10
        assert api(
            "2fa/disable",
            token,
            dict(password=credentials["password"], code=otp.at(anchor + 30)),
        )["disabled"]
        assert not api("2fa/status", token)["enabled"]


if __name__ == "__main__":
    for target in ("P", "G"):
        run(target)
    print("Two-factor lifecycle passed")
