package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

func randomB64(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newDeviceKey returns "dvk_" + base64url of 32 random bytes.
func newDeviceKey() (string, error) {
	s, err := randomB64(32)
	if err != nil {
		return "", err
	}
	return "dvk_" + s, nil
}

// newDeviceID returns "dev_" + base64url of 12 random bytes.
func newDeviceID() (string, error) {
	s, err := randomB64(12)
	if err != nil {
		return "", err
	}
	return "dev_" + s, nil
}

// newInviteToken returns base64url of 32 random bytes.
func newInviteToken() (string, error) { return randomB64(32) }

func newInviteID() (string, error) {
	s, err := randomB64(12)
	if err != nil {
		return "", err
	}
	return "inv_" + s, nil
}

// hashSecret returns hex(sha256(s)); only hashes of keys and tokens are stored.
func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
