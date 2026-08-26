package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func TestAuthLoginAuthenticateLogoutLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 26, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	hash, err := bcrypt.GenerateFromPassword([]byte("launch-safe"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store.data.users["engineer-1"] = domain.User{
		ID: "engineer-1", Email: "engineer@example.test", PasswordHash: string(hash),
		Role: domain.RoleEngineer, SiteID: "site-1", Active: true, CreatedAt: now,
	}
	service := NewAuthService(store, 2*time.Hour, func() time.Time { return now })
	result, err := service.Login(context.Background(), " Engineer@Example.Test ", "launch-safe")
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if result.Token == "" {
		t.Fatal("login returned empty token")
	}
	if !result.ExpiresAt.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("unexpected expiry: %s", result.ExpiresAt)
	}
	if result.User.PasswordHash != string(hash) {
		t.Fatal("service should retain internal user hash for repository object")
	}
	principal, err := service.Authenticate(context.Background(), result.Token)
	if err != nil {
		t.Fatalf("authenticate failed: %v", err)
	}
	if principal.UserID != "engineer-1" || principal.SiteID != "site-1" || principal.Role != domain.RoleEngineer {
		t.Fatalf("unexpected principal: %+v", principal)
	}
	if err := service.Logout(context.Background(), result.Token); err != nil {
		t.Fatalf("logout failed: %v", err)
	}
	if _, err := service.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("revoked session should be unauthorized, got %v", err)
	}
}

func TestAuthRejectsInvalidCredentialsAndInactiveUsers(t *testing.T) {
	now := time.Date(2026, 8, 26, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct"), bcrypt.MinCost)
	store.data.users["operator-1"] = domain.User{
		ID: "operator-1", Email: "operator@example.test", PasswordHash: string(hash),
		Role: domain.RoleOperator, SiteID: "site-1", Active: true,
	}
	service := NewAuthService(store, time.Hour, func() time.Time { return now })
	cases := []struct{ name, email, password string }{
		{name: "missing email", email: "", password: "correct"},
		{name: "missing password", email: "operator@example.test", password: ""},
		{name: "wrong password", email: "operator@example.test", password: "incorrect"},
		{name: "unknown user", email: "absent@example.test", password: "correct"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := service.Login(context.Background(), tc.email, tc.password); err == nil {
				t.Fatal("expected login failure")
			}
		})
	}
	user := store.data.users["operator-1"]
	user.Active = false
	store.data.users[user.ID] = user
	if _, err := service.Login(context.Background(), user.Email, "correct"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("inactive user should be unauthorized, got %v", err)
	}
}

func TestAuthSessionExpiresAtBoundary(t *testing.T) {
	now := time.Date(2026, 8, 26, 9, 0, 0, 0, time.UTC)
	clock := now
	store := newFakeStore()
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct"), bcrypt.MinCost)
	store.data.users["auditor-1"] = domain.User{ID: "auditor-1", Email: "audit@example.test", PasswordHash: string(hash), Role: domain.RoleAuditor, SiteID: "site-1", Active: true}
	service := NewAuthService(store, 30*time.Minute, func() time.Time { return clock })
	result, err := service.Login(context.Background(), "audit@example.test", "correct")
	if err != nil {
		t.Fatal(err)
	}
	clock = result.ExpiresAt.Add(-time.Nanosecond)
	if _, err := service.Authenticate(context.Background(), result.Token); err != nil {
		t.Fatalf("session should still be valid: %v", err)
	}
	clock = result.ExpiresAt
	if _, err := service.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrExpired) {
		t.Fatalf("session should expire at exact boundary, got %v", err)
	}
}

func TestAuthHonorsCancelledContext(t *testing.T) {
	store := newFakeStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	service := NewAuthService(store, time.Hour, time.Now)
	if _, err := service.Login(ctx, "any@example.test", "password"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context should propagate, got %v", err)
	}
}
