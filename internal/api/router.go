// Package api maps the HTTP surface to the modules.
package api

import (
	"log"
	"net/http"
	"time"

	"tomatolive/internal/auth"
	"tomatolive/internal/config"
	"tomatolive/internal/model"
	"tomatolive/internal/ratelimit"
	"tomatolive/internal/realtime"
)

type server struct {
	cfg     config.Config
	store   model.Store
	tickets realtime.TicketStore
	hub     *realtime.Hub
	limiter ratelimit.Limiter
}

func Router(cfg config.Config, store model.Store) http.Handler {
	// A store that can keep tickets (Redis) takes over from memory.
	tickets, ok := store.(realtime.TicketStore)
	if !ok {
		tickets = &realtime.Tickets{}
	}
	hub := &realtime.Hub{}
	if src, ok := store.(model.Source); ok {
		if err := src.Watch(hub); err != nil {
			// Tracking still refreshes every 15 s without announcements.
			log.Printf("tracking: %v", err)
		}
	}
	limiter, ok := store.(ratelimit.Limiter)
	if !ok {
		limiter = &ratelimit.Memory{}
	}
	s := server{cfg, store, tickets, hub, limiter}
	mux := http.NewServeMux()
	everyone := []string{auth.Customer, auth.Restaurant, auth.Rider, auth.Admin}

	mux.HandleFunc("POST /api/support/ask", s.require(s.limited("support", cfg.SupportPerMinute, time.Minute, subject, s.ask), auth.Customer))
	mux.HandleFunc("GET /api/admin/delays", s.require(s.delays, auth.Admin))
	mux.HandleFunc("GET /api/orders/{id}/track", s.track)
	mux.HandleFunc("POST /api/orders/{id}/track-ticket", s.require(s.trackTicket, auth.Customer))
	mux.HandleFunc("GET /api/admin/alerts", s.require(s.alerts, auth.Admin))
	mux.HandleFunc("POST /api/orders", s.require(s.limited("orders", cfg.OrdersPerMinute, time.Minute, subject, s.createOrder), auth.Customer))
	mux.HandleFunc("POST /api/riders/{id}/location", s.require(s.limited("pings", cfg.PingsPerSecond, time.Second, subject, s.location), auth.Rider))
	mux.HandleFunc("POST /api/riders/{id}/offers/{offerId}/accept", s.require(s.accept, auth.Rider))
	mux.HandleFunc("POST /api/auth/register", s.limited("auth", cfg.LoginPerMinute, time.Minute, clientIP, s.register))
	mux.HandleFunc("POST /api/auth/login", s.limited("auth", cfg.LoginPerMinute, time.Minute, clientIP, s.login))
	mux.HandleFunc("GET /api/auth/me", s.require(s.me, everyone...))
	mux.HandleFunc("GET /api/orders/{id}", s.require(s.getOrder, everyone...))
	mux.HandleFunc("POST /api/orders/{id}/status", s.require(s.updateStatus, everyone...))
	mux.HandleFunc("GET /api/riders/{id}/offers", s.require(s.listOffers, auth.Rider))
	mux.HandleFunc("POST /api/payments/webhook", s.webhook)
	mux.HandleFunc("PUT /api/restaurants/{id}/location", s.require(s.setLocation, auth.Restaurant))
	mux.HandleFunc("PUT /api/restaurants/{id}/menu/{itemId}", s.require(s.setMenuItem, auth.Restaurant))
	mux.HandleFunc("GET /api/restaurants/{id}/menu", s.require(s.menu, everyone...))
	mux.HandleFunc("GET /openapi.json", serveSpec)
	mux.HandleFunc("GET /docs", serveDocs)
	if cfg.EvalHooks {
		mux.HandleFunc("POST /api/eval/actors", s.createActors)
	}
	return mux
}
