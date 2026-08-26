package config

import (
	"strings"
	"testing"
	"time"
)

var configKeys = []string{
	"HTTP_ADDR",
	"DATABASE_URL",
	"SESSION_TTL",
	"WORKER_POLL_INTERVAL",
	"WORKER_LEASE_DURATION",
	"WORKER_MAX_ATTEMPTS",
	"SHUTDOWN_TIMEOUT",
}

func clearConfigEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range configKeys {
		t.Setenv(key, "")
	}
}

func TestLoadUsesOperationalDefaults(t *testing.T) {
	clearConfigEnvironment(t)
	t.Setenv("DATABASE_URL", "postgres://operator:secret@database/orbital")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Fatalf("HTTP address = %q", cfg.HTTPAddr)
	}
	if cfg.SessionTTL != 12*time.Hour {
		t.Fatalf("session TTL = %s", cfg.SessionTTL)
	}
	if cfg.WorkerPoll != 2*time.Second {
		t.Fatalf("worker poll = %s", cfg.WorkerPoll)
	}
	if cfg.WorkerLease != 30*time.Second {
		t.Fatalf("worker lease = %s", cfg.WorkerLease)
	}
	if cfg.WorkerMaxAttempts != 5 {
		t.Fatalf("worker max attempts = %d", cfg.WorkerMaxAttempts)
	}
	if cfg.ShutdownTimeout != 15*time.Second {
		t.Fatalf("shutdown timeout = %s", cfg.ShutdownTimeout)
	}
}

func TestLoadUsesExplicitSettings(t *testing.T) {
	clearConfigEnvironment(t)
	t.Setenv("HTTP_ADDR", "127.0.0.1:9090")
	t.Setenv("DATABASE_URL", "postgres://database/orbital")
	t.Setenv("SESSION_TTL", "45m")
	t.Setenv("WORKER_POLL_INTERVAL", "250ms")
	t.Setenv("WORKER_LEASE_DURATION", "8s")
	t.Setenv("WORKER_MAX_ATTEMPTS", "12")
	t.Setenv("SHUTDOWN_TIMEOUT", "7s")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load explicit settings: %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9090" || cfg.DatabaseURL != "postgres://database/orbital" {
		t.Fatalf("unexpected endpoints: %+v", cfg)
	}
	if cfg.SessionTTL != 45*time.Minute || cfg.WorkerPoll != 250*time.Millisecond {
		t.Fatalf("unexpected timings: %+v", cfg)
	}
	if cfg.WorkerLease != 8*time.Second || cfg.ShutdownTimeout != 7*time.Second {
		t.Fatalf("unexpected lifecycle timings: %+v", cfg)
	}
	if cfg.WorkerMaxAttempts != 12 {
		t.Fatalf("max attempts = %d", cfg.WorkerMaxAttempts)
	}
}

func TestLoadRequiresDatabaseURL(t *testing.T) {
	clearConfigEnvironment(t)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("expected DATABASE_URL error, got %v", err)
	}
}

func TestLoadRejectsInvalidDurations(t *testing.T) {
	for _, test := range []struct {
		name  string
		key   string
		value string
	}{
		{name: "invalid session TTL", key: "SESSION_TTL", value: "tomorrow"},
		{name: "zero poll", key: "WORKER_POLL_INTERVAL", value: "0s"},
		{name: "negative lease", key: "WORKER_LEASE_DURATION", value: "-1s"},
		{name: "invalid shutdown", key: "SHUTDOWN_TIMEOUT", value: "later"},
	} {
		t.Run(test.name, func(t *testing.T) {
			clearConfigEnvironment(t)
			t.Setenv("DATABASE_URL", "postgres://database/orbital")
			t.Setenv(test.key, test.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "duration settings") {
				t.Fatalf("expected duration error, got %v", err)
			}
		})
	}
}

func TestLoadRejectsAttemptLimits(t *testing.T) {
	for _, value := range []string{"invalid", "0", "101", "-4"} {
		t.Run(value, func(t *testing.T) {
			clearConfigEnvironment(t)
			t.Setenv("DATABASE_URL", "postgres://database/orbital")
			t.Setenv("WORKER_MAX_ATTEMPTS", value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "between 1 and 100") {
				t.Fatalf("expected attempt limit error, got %v", err)
			}
		})
	}
}

func TestDurationAndIntegerFallbacks(t *testing.T) {
	clearConfigEnvironment(t)
	if got := duration("SESSION_TTL", 3*time.Hour); got != 3*time.Hour {
		t.Fatalf("duration fallback = %s", got)
	}
	if got := integer("WORKER_MAX_ATTEMPTS", 9); got != 9 {
		t.Fatalf("integer fallback = %d", got)
	}
	if got := env("HTTP_ADDR", "fallback"); got != "fallback" {
		t.Fatalf("string fallback = %q", got)
	}
}
