// Package payment verifies payment webhooks.
package payment

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

var (
	ErrSignature = errors.New("invalid signature")
	ErrStale     = errors.New("timestamp outside tolerance")
)

// Event is the webhook body.
type Event struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		OrderID string `json:"order_id"`
		Amount  int64  `json:"amount"`
	} `json:"data"`
}

const Succeeded = "payment.succeeded"

func mac(secret, ts string, body []byte) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(body)
	return m.Sum(nil)
}

// Header builds an X-Signature value: t=<unix seconds>,v1=<hex HMAC>.
func Header(secret string, at time.Time, body []byte) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac(secret, ts, body))
}

// Verify checks an X-Signature header against the raw body.
func Verify(secret, header string, body []byte, now time.Time) error {
	t, v1, ok := strings.Cut(header, ",")
	ts, okT := strings.CutPrefix(t, "t=")
	sigHex, okV := strings.CutPrefix(v1, "v1=")
	sig, err := hex.DecodeString(sigHex)
	if secret == "" || !ok || !okT || !okV || err != nil || !hmac.Equal(mac(secret, ts, body), sig) {
		return ErrSignature
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrStale
	}
	if d := now.Sub(time.Unix(sec, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return ErrStale
	}
	return nil
}
