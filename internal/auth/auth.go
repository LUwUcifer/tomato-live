// Package auth handles passwords, roles and JWTs.
//
// TODO: single-use WebSocket ticket, 30 s TTL.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const (
	Customer   = "customer"
	Restaurant = "restaurant"
	Rider      = "rider"
	Admin      = "admin"
)

const TokenTTL = 24 * time.Hour

const iterations = 600_000

// SelfRegister reports whether anyone may sign up with the role.
// Admins are created from the environment only.
func SelfRegister(role string) bool {
	return role == Customer || role == Restaurant || role == Rider
}

func derive(password string, salt []byte, n int) []byte {
	// Cannot fail for SHA-256 and a 32-byte key outside FIPS-only mode.
	k, err := pbkdf2.Key(sha256.New, password, salt, n, 32)
	if err != nil {
		panic(err)
	}
	return k
}

// HashPassword returns "iterations$salt$key".
func HashPassword(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return strconv.Itoa(iterations) + "$" + hex.EncodeToString(salt) + "$" +
		hex.EncodeToString(derive(password, salt, iterations))
}

func CheckPassword(hash, password string) bool {
	p := strings.Split(hash, "$")
	if len(p) != 3 {
		return false
	}
	n, err1 := strconv.Atoi(p[0])
	salt, err2 := hex.DecodeString(p[1])
	want, err3 := hex.DecodeString(p[2])
	if err1 != nil || err2 != nil || err3 != nil || n < 1 {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, n), want) == 1
}
