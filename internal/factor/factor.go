// Package factor handles secret storage and one-time credential verification.
package factor

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

func box(key []byte) (cipher.AEAD, error) {
	k, e := hkdf.Key(sha256.New, key, nil, "beecount/totp/v1", 32)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(k)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func Setup(key []byte, uid, email string) (secret, uri, encrypted string, err error) {
	k, e := totp.Generate(totp.GenerateOpts{Issuer: "BeeCount", AccountName: email, SecretSize: 20})
	if e != nil {
		return "", "", "", e
	}
	a, e := box(key)
	if e != nil {
		return "", "", "", e
	}
	ciphertext := a.Seal(nil, nil, []byte(k.Secret()), []byte(uid))
	return k.Secret(), k.URL(), base64.RawStdEncoding.EncodeToString(ciphertext), nil
}
func openSecret(key []byte, uid, encrypted string) ([]byte, error) {
	a, e := box(key)
	if e != nil {
		return nil, e
	}
	data, e := base64.RawStdEncoding.DecodeString(encrypted)
	if e != nil || len(data) < a.Overhead() {
		return nil, errors.New("invalid factor envelope")
	}
	secret, e := a.Open(nil, nil, data, []byte(uid))
	if e != nil {
		return nil, e
	}
	return secret, nil
}
func CheckKey(key []byte, uid, encrypted string) error {
	_, e := openSecret(key, uid, encrypted)
	return e
}
func Verify(key []byte, uid, encrypted, code string, previous int64, clock time.Time) (int64, error) {
	secret, e := openSecret(key, uid, encrypted)
	if e != nil {
		return 0, e
	}
	for _, offset := range []int64{0, -1, 1} {
		step := clock.Unix()/30 + offset
		if step <= previous {
			continue
		}
		ok, e := totp.ValidateCustom(code, string(secret), time.Unix(step*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if e == nil && ok {
			return step, nil
		}
	}
	return -1, nil
}
func RecoveryHash(key []byte, uid, code string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("beecount/recovery/v1\x00" + uid + "\x00" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))))
	return base64.RawStdEncoding.EncodeToString(mac.Sum(nil))
}
func Recovery(key []byte, uid string) (plain, hashes []string) {
	for range 10 {
		var buf [5]byte
		rand.Read(buf[:])
		text := strings.ToLower(base32.StdEncoding.EncodeToString(buf[:]))
		plain = append(plain, text[:4]+"-"+text[4:])
		hashes = append(hashes, RecoveryHash(key, uid, text))
	}
	return
}
