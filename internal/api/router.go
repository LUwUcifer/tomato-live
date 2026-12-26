// Package api maps the HTTP surface to the modules.
package api

import (
	"net/http"
	"time"

	"tomatolive/internal/auth"
	"tomatolive/internal/config"
	"tomatolive/internal/httpx"
	"tomatolive/internal/memstore"
)

// Pending lists endpoints in the design that still return 501.
var Pending = []string{
	"POST /api/auth/register",
	"POST /api/auth/login",
	"GET /api/admin/alerts",
	"POST /api/orders",
	"POST /api/orders/{id}/status",
	"GET /api/orders/{id}/track",
	"POST /api/orders/{id}/track-ticket",
	"POST /api/riders/{id}/location",
	"POST /api/riders/{id}/offers/{offerId}/accept",
	"POST /api/support/ask",
}

type server struct {
	cfg   config.Config
	store *memstore.Store
}

func Router(cfg config.Config, store *memstore.Store) http.Handler {
	s := server{cfg, store}
	mux := http.NewServeMux()
	for _, r := range Pending {
		mux.HandleFunc(r, func(w http.ResponseWriter, _ *http.Request) {
			httpx.WriteError(w, http.StatusNotImplemented, "not_implemented", "endpoint not implemented yet", nil)
		})
	}
	mux.HandleFunc("GET /api/orders/{id}", s.getOrder)
	mux.HandleFunc("GET /api/riders/{id}/offers", s.listOffers)
	mux.HandleFunc("POST /api/payments/webhook", s.webhook)
	mux.HandleFunc("GET /openapi.json", serveSpec)
	mux.HandleFunc("GET /docs", serveDocs)
	if cfg.EvalHooks {
		mux.HandleFunc("POST /api/eval/actors", s.createActors)
	}
	return mux
}

// claims writes a 401 and returns false when the bearer token is bad.
func (s server) claims(w http.ResponseWriter, r *http.Request) (auth.Claims, bool) {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) > len(prefix) && h[:len(prefix)] == prefix {
		if c, err := auth.Parse(s.cfg.JWTSecret, h[len(prefix):], time.Now()); err == nil {
			return c, true
		}
	}
	httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid token", nil)
	return auth.Claims{}, false
}
