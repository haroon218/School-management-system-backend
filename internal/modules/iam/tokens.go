package iam

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// newOpaqueToken returns a random 256-bit URL-safe token and its SHA-256 hash (only the hash is stored).
func newOpaqueToken() (token string, hash []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error (Go ≥ 1.24)
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token)
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
