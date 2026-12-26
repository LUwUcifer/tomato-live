package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrToken = errors.New("invalid token")

type Claims struct {
	Subject string `json:"sub"`
	Role    string `json:"role"`
	Expires int64  `json:"exp"`
}

var b64 = base64.RawURLEncoding

const header = `{"alg":"HS256","typ":"JWT"}`

func sign(secret, data string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(data))
	return b64.EncodeToString(m.Sum(nil))
}

// Issue returns an HS256 JWT.
func Issue(secret string, c Claims) string {
	body, _ := json.Marshal(c)
	data := b64.EncodeToString([]byte(header)) + "." + b64.EncodeToString(body)
	return data + "." + sign(secret, data)
}

// Parse accepts only the header Issue writes, so the algorithm cannot be swapped.
func Parse(secret, token string, now time.Time) (Claims, error) {
	var c Claims
	p := strings.Split(token, ".")
	if len(p) != 3 || p[0] != b64.EncodeToString([]byte(header)) ||
		!hmac.Equal([]byte(sign(secret, p[0]+"."+p[1])), []byte(p[2])) {
		return c, ErrToken
	}
	body, err := b64.DecodeString(p[1])
	if err != nil || json.Unmarshal(body, &c) != nil || now.Unix() >= c.Expires {
		return Claims{}, ErrToken
	}
	return c, nil
}
