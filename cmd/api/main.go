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
	"tomatolive/internal/jobs"
	"tomatolive/internal/memstore"
	"tomatolive/internal/model"
	"tomatolive/internal/pgstore"
	"tomatolive/internal/routing"
)

func main() {
	cfg := config.Load()
	if cfg.JWTSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}
	ctx := context.Background()
	var store model.Store
	var outbox jobs.Outbox // nil without a database
	if cfg.DatabaseURL == "" {
		log.Print("WARNING: DATABASE_URL is not set; data is kept in memory and lost on restart")
		store = memstore.New()
	} else {
		db, err := pgstore.Open(ctx, cfg.DatabaseURL, cfg.RedisAddr)
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		store, outbox = db, db
	}
	if cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		// An existing admin is left unchanged.
		if _, _, err := store.AddUser(ctx, model.Actor{
			Email: strings.ToLower(cfg.AdminEmail), Role: auth.Admin,
			PasswordHash: auth.HashPassword(cfg.AdminPassword),
		}); err != nil {
			log.Fatalf("create admin: %v", err)
		}
	}
	engine := dispatch.Engine{Store: store, Router: routing.OSRM{
		BaseURL: cfg.OSRMURL, Client: http.DefaultClient, TrafficFactor: 1,
	}, Surge: &dispatch.Surge{}}
	if outbox != nil {
		stop, err := jobs.Start(cfg.RedisAddr, outbox, engine)
		if err != nil {
			log.Fatalf("jobs: %v", err)
		}
		defer stop()
	} else {
		go func() {
			for now := range time.Tick(time.Second) {
				engine.Tick(ctx, now)
			}
		}()
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Router(cfg, store),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on %s", cfg.Addr)
	log.Fatal(srv.ListenAndServe())
}
