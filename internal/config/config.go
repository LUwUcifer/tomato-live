// Package config reads settings from the environment.
package config

import (
	"os"
	"strings"
)

type Config struct {
	Addr, DatabaseURL, RedisAddr, OSRMURL string
	JWTSecret, WebhookSecret              string
	AnthropicAPIKey, AnthropicModel       string
	AdminEmail, AdminPassword             string
	AllowedOrigins                        []string
	EvalHooks                             bool
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func Load() Config {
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
		EvalHooks:       env("ENABLE_EVAL_HOOKS", "false") == "true",
	}
}
