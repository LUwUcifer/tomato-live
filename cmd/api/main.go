// Command api runs the Tomato Live modular monolith.
package main

import (
	"log"
	"net/http"
	"strings"
	"time"

	"tomatolive/internal/api"
	"tomatolive/internal/auth"
	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
)

func main() {
	cfg := config.Load()
	if cfg.JWTSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}
	store := memstore.New()
	if cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		store.AddUser(memstore.Actor{
			Email: strings.ToLower(cfg.AdminEmail), Role: auth.Admin,
			PasswordHash: auth.HashPassword(cfg.AdminPassword),
		})
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Router(cfg, store),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on %s", cfg.Addr)
	log.Fatal(srv.ListenAndServe())
}
