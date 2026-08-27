package main

import (
	"bytes"
	"log/slog"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunReturnsWhenHTTPAddressIsAlreadyInUse(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve HTTP address: %v", err)
	}
	defer listener.Close()

	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("HTTP_ADDR", listener.Addr().String())
	t.Setenv("BOOTSTRAP_EMAIL", "")
	t.Setenv("BOOTSTRAP_PASSWORD", "")
	t.Setenv("WORKER_POLL_INTERVAL", "5ms")
	t.Setenv("SHUTDOWN_TIMEOUT", "500ms")

	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	done := make(chan error, 1)
	go func() { done <- run(logger) }()

	select {
	case runErr := <-done:
		if runErr == nil {
			t.Fatal("run returned nil after listener bind failure")
		}
		message := strings.ToLower(runErr.Error())
		if !strings.Contains(message, "address already in use") && !strings.Contains(message, "bind") {
			t.Fatalf("run returned unrelated error: %v", runErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop after the HTTP listener failed to bind")
	}
}
