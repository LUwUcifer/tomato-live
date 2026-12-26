package payment

import (
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"id":"evt_1"}`)
	h := Header("s", now, body)
	if err := Verify("s", h, body, now); err != nil {
		t.Fatal(err)
	}
	if Verify("s", h, []byte(`{}`), now) != ErrSignature {
		t.Fatal("tampered body accepted")
	}
	if Verify("s", "v1=00", body, now) != ErrSignature {
		t.Fatal("malformed header accepted")
	}
	if Verify("s", h, body, now.Add(6*time.Minute)) != ErrStale {
		t.Fatal("stale timestamp accepted")
	}
}
