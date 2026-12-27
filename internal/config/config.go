// Package config reads settings from the environment.
package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr, DatabaseURL, RedisAddr, OSRMURL string
	JWTSecret, WebhookSecret              string
	AnthropicAPIKey, AnthropicModel       string
	AnthropicURL                          string // for tests; "" is the real API
	AdminEmail, AdminPassword             string
	AllowedOrigins                        []string
	EvalHooks                             bool
	// Calls allowed per window; 0 turns a limit off.
	LoginPerMinute, OrdersPerMinute  int
	PingsPerSecond, SupportPerMinute int
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return fallback
}

func Load() Config {
	// The evaluation deployment sends many sign-ups from one address and
	// 300 orders in 2 minutes, perhaps from very few customers.
	eval := env("ENABLE_EVAL_HOOKS", "false") == "true"
	login, orders := 10, 60
	if eval {
		login, orders = 60, 300
	}
	return Config{
		Addr:            env("ADDR", ":8080"),
		DatabaseURL:     env("DATABASE_URL", ""),
		RedisAddr:       env("REDIS_ADDR", "redis:6379"),
		OSRMURL:         env("OSRM_URL", "http://osrm:5000"),
		JWTSecret:       env("JWT_SECRET", ""),
		WebhookSecret:   env("WEBHOOK_SECRET", ""),
		AnthropicAPIKey: env("ANTHROPIC_API_KEY", ""),
		AnthropicModel:  env("ANTHROPIC_MODEL", ""),
		AdminEmail:      env("ADMIN_EMAIL", ""),
		AdminPassword:   env("ADMIN_PASSWORD", ""),
		AllowedOrigins:  strings.Fields(env("ALLOWED_ORIGINS", "")),
		EvalHooks:       eval,

		LoginPerMinute:   envInt("LIMIT_LOGIN_PER_MINUTE", login),
		OrdersPerMinute:  envInt("LIMIT_ORDERS_PER_MINUTE", orders),
		PingsPerSecond:   envInt("LIMIT_PINGS_PER_SECOND", 2),
		SupportPerMinute: envInt("LIMIT_SUPPORT_PER_MINUTE", 5),
	}
}
