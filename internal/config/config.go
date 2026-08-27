package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr          string
	DatabaseURL       string
	SessionTTL        time.Duration
	WorkerPoll        time.Duration
	WorkerLease       time.Duration
	WorkerMaxAttempts int
	ShutdownTimeout   time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:          env("HTTP_ADDR", ":8080"),
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		SessionTTL:        duration("SESSION_TTL", 12*time.Hour),
		WorkerPoll:        duration("WORKER_POLL_INTERVAL", 2*time.Second),
		WorkerLease:       duration("WORKER_LEASE_DURATION", 30*time.Second),
		WorkerMaxAttempts: integer("WORKER_MAX_ATTEMPTS", 5),
		ShutdownTimeout:   duration("SHUTDOWN_TIMEOUT", 15*time.Second),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if cfg.SessionTTL <= 0 || cfg.WorkerPoll <= 0 || cfg.WorkerLease <= 0 || cfg.ShutdownTimeout <= 0 {
		return Config{}, errors.New("duration settings must be positive")
	}
	if cfg.WorkerMaxAttempts < 1 || cfg.WorkerMaxAttempts > 100 {
		return Config{}, fmt.Errorf("WORKER_MAX_ATTEMPTS must be between 1 and 100")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func duration(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return -1
	}
	return parsed
}

func integer(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return -1
	}
	return parsed
}
