package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"tomatolive/internal/auth"
	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
)

type ctxKey struct{}

// require allows the request only with a valid token for one of the roles.
func (s server) require(next http.HandlerFunc, roles ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		c, err := auth.Parse(s.cfg.JWTSecret, token, time.Now())
		if !ok || err != nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid token", nil)
			return
		}
		if !slices.Contains(roles, c.Role) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "role not allowed", nil)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, c)))
	}
}

// claims is valid only inside a handler wrapped by require.
func claims(r *http.Request) auth.Claims {
	c, _ := r.Context().Value(ctxKey{}).(auth.Claims)
	return c
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

type user struct {
	ID    string `json:"id"`
	Email string `json:"email,omitempty"`
	Role  string `json:"role"`
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v) != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", nil)
		return false
	}
	return true
}

func normalise(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func (s server) session(w http.ResponseWriter, status int, a model.Actor) {
	token := auth.Issue(s.cfg.JWTSecret, auth.Claims{
		Subject: a.ID, Role: a.Role, Expires: time.Now().Add(auth.TokenTTL).Unix(),
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"token": token, "user": user{a.ID, a.Email, a.Role}})
}

func (s server) register(w http.ResponseWriter, r *http.Request) {
	var q credentials
	if !decode(w, r, &q) {
		return
	}
	email := normalise(q.Email)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(q.Password) < 8 || len(q.Password) > 128 || !auth.SelfRegister(q.Role) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request",
			"need a valid email, a password of 8 to 128 characters and role customer, restaurant or rider", nil)
		return
	}
	a := model.Actor{Email: email, PasswordHash: auth.HashPassword(q.Password), Role: q.Role}
	if q.Role == auth.Rider {
		a.Capacity = 2
	}
	a, ok, err := s.store.AddUser(r.Context(), a)
	if err != nil {
		internal(w, err)
		return
	}
	if !ok {
		httpx.WriteError(w, http.StatusConflict, "email_taken", "email already registered", nil)
		return
	}
	s.session(w, http.StatusCreated, a)
}

// dummyHash keeps the timing similar when the email is unknown.
var dummyHash = auth.HashPassword("not-a-real-password")

func (s server) login(w http.ResponseWriter, r *http.Request) {
	var q credentials
	if !decode(w, r, &q) {
		return
	}
	a, found, err := s.store.UserByEmail(r.Context(), normalise(q.Email))
	if err != nil {
		internal(w, err)
		return
	}
	hash := a.PasswordHash
	if !found {
		hash = dummyHash
	}
	if len(q.Password) > 128 || !auth.CheckPassword(hash, q.Password) || !found {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_credentials", "wrong email or password", nil)
		return
	}
	s.session(w, http.StatusOK, a)
}

func (s server) me(w http.ResponseWriter, r *http.Request) {
	c := claims(r)
	writeJSON(w, user{ID: c.Subject, Role: c.Role})
}
