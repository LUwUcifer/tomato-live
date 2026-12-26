// Command api runs the Tomato Live modular monolith.
package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"tomatolive/internal/api"
	"tomatolive/internal/auth"
	"tomatolive/internal/config"
	"tomatolive/internal/dispatch"
	"tomatolive/internal/memstore"
	"tomatolive/internal/routing"
)

func main() {
	cfg := config.Load()
	if cfg.JWTSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}
	store := memstore.New()
	if cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		if _, _, err := store.AddUser(context.Background(), memstore.Actor{
			Email: strings.ToLower(cfg.AdminEmail), Role: auth.Admin,
			PasswordHash: auth.HashPassword(cfg.AdminPassword),
		}); err != nil {
			log.Fatalf("create admin: %v", err)
		}
	}
	engine := dispatch.Engine{Store: store, Router: routing.OSRM{
		BaseURL: cfg.OSRMURL, Client: http.DefaultClient, TrafficFactor: 1,
	}}
	go func() {
		for now := range time.Tick(time.Second) {
			engine.Tick(context.Background(), now)
		}
	}()
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Router(cfg, store),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on %s", cfg.Addr)
	log.Fatal(srv.ListenAndServe())
}
