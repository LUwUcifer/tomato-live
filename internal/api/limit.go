package api

import (
	"log"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tomatolive/internal/httpx"
)

// limited allows max calls per window for each caller. 0 means no limit.
func (s server) limited(group string, max int, window time.Duration, who func(*http.Request) string, next http.HandlerFunc) http.HandlerFunc {
	if max <= 0 {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ok, retry, err := s.limiter.Allow(r.Context(), group+":"+who(r), max, window)
		if err != nil {
			log.Printf("rate limit: %v", err) // a counter fault must not block orders
		} else if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
			httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests", nil)
			return
		}
		next(w, r)
	}
}

func subject(r *http.Request) string { return claims(r).Subject }

// clientIP trusts X-Forwarded-For only from a proxy on a private network,
// and then only the entry that proxy added.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" && ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
		parts := strings.Split(fwd, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return host
}
