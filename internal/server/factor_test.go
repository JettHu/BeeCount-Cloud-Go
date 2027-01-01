package server

import (
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestFactorReplayAndRestore(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("k", 48)
	s := open(dir, key)
	defer func() { s.Close() }()
	creds := M{"email": "otp@example.org", "password": "temporary", "device_id": "first"}
	a := call(t, s, "", "/auth/register", creds, 200)
	token := a["access_token"].(string)
	other := call(t, s, "", "/auth/login", creds, 200)
	setup := call(t, s, token, "/auth/2fa/setup", M{}, 200)
	code, e := totp.GenerateCode(setup["secret"].(string), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	result := call(t, s, token, "/auth/2fa/confirm", M{"code": code}, 200)
	call(t, s, other["access_token"].(string), "/auth/2fa/status", nil, 401)
	call(t, s, token, "/auth/2fa/setup", M{}, 409)
	recovery := result["recovery_codes"].([]any)[0].(string)
	login := func() M {
		resp := call(t, s, "", "/auth/login", creds, 200)
		if resp["access_token"] != nil {
			t.Fatal("password issued token")
		}
		return M{"challenge_token": resp["challenge_token"], "method": "recovery_code", "code": recovery, "device_id": "other"}
	}
	challenge := login()
	verify := "/auth/2fa/verify"
	call(t, s, "", verify, M{"challenge_token": challenge["challenge_token"], "code": code}, 401)
	v := call(t, s, "", verify, challenge, 200)
	call(t, s, "", verify, challenge, 401)
	call(t, s, "", "/auth/refresh", M{"refresh_token": v["refresh_token"]}, 200)
	s.Close()
	if bad, err := newServer(dir, strings.Repeat("z", 48)); err == nil {
		bad.Close()
		t.Fatal("wrong key accepted")
	}
	s = open(dir, key)
	call(t, s, "", verify, login(), 401)
	next := login()
	next["code"] = result["recovery_codes"].([]any)[1]
	call(t, s, "", verify, next, 200)
}

func TestTOTPLogin(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("k", 48))
	defer s.Close()
	creds := M{"email": "login@example.org", "password": "temporary", "device_id": "first", "client_type": "app"}
	token := call(t, s, "", "/auth/register", creds, 200)["access_token"].(string)
	setup := call(t, s, token, "/auth/2fa/setup", M{}, 200)
	secret := setup["secret"].(string)
	code, e := totp.GenerateCode(secret, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	call(t, s, token, "/auth/2fa/confirm", M{"code": code}, 200)
	login := call(t, s, "", "/auth/login", creds, 200)
	challenge := login["challenge_token"]
	next, e := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	v := call(t, s, "", "/auth/2fa/verify", M{"challenge_token": challenge, "code": next, "client_type": "web"}, 200)
	if s.verify(v["access_token"].(string)).webRead {
		t.Fatal("verification changed token scope")
	}
}
