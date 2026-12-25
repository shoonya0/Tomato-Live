// Package config loads settings from environment variables.
package config

import (
	"errors"
	"os"
	"strconv"
)

type Config struct {
	Addr                string
	DatabaseURL         string
	RedisURL            string
	JWTSecret           string
	WebhookSecret       string
	EvalEnabled         bool
	OfferTTLSeconds     int
	RiderOfflineSeconds int
	RateBurst           int
	RatePerSec          float64
	IPBurst             int
	IPPerSec            float64
}

func Load() (*Config, error) {
	c := &Config{
		Addr:                get("ADDR", ":8080"),
		DatabaseURL:         get("DATABASE_URL", "postgres://tomato:tomato@localhost:5432/tomato?sslmode=disable"),
		RedisURL:            get("REDIS_URL", "redis://localhost:6379/0"),
		JWTSecret:           os.Getenv("JWT_SECRET"),
		WebhookSecret:       get("WEBHOOK_SECRET", "whsec_aiopen_r2_test"),
		EvalEnabled:         get("EVAL_ENABLED", "false") == "true",
		OfferTTLSeconds:     getInt("OFFER_TTL_SECONDS", 30),
		RiderOfflineSeconds: getInt("RIDER_OFFLINE_SECONDS", 60),
		RateBurst:           getInt("RATE_BURST", 120),
		RatePerSec:          getFloat("RATE_PER_SEC", 60),
		IPBurst:             getInt("RATE_IP_BURST", 3000),
		IPPerSec:            getFloat("RATE_IP_PER_SEC", 1500),
	}
	if c.RateBurst < 1 || c.RatePerSec <= 0 || c.IPBurst < 1 || c.IPPerSec <= 0 {
		return nil, errors.New("RATE_BURST, RATE_PER_SEC, RATE_IP_BURST and RATE_IP_PER_SEC must be > 0")
	}
	if c.JWTSecret == "" {
		return nil, errors.New("JWT_SECRET is required")
	}
	return c, nil
}

func get(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func getInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func getFloat(k string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(k), 64); err == nil {
		return v
	}
	return def
}
