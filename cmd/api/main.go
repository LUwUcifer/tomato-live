// Command api runs the Tomato Live modular monolith.
package main

import (
	"log"
	"net/http"
	"time"

	"tomatolive/internal/api"
	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
)

func main() {
	cfg := config.Load()
	if cfg.JWTSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Router(cfg, memstore.New()),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on %s", cfg.Addr)
	log.Fatal(srv.ListenAndServe())
}
