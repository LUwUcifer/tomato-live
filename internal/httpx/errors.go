// Package httpx holds the shared error shape.
package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Details   any    `json:"details"`
	RequestID string `json:"request_id"`
}

func WriteError(w http.ResponseWriter, status int, code, msg string, details any) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Error{code, msg, details, hex.EncodeToString(b)})
}
