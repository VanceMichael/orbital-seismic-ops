package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type splitAuthStore struct {
	*fakeStore
	sessionRead  chan struct{}
	continueAuth chan struct{}
	reads        int
}

func (s *splitAuthStore) Read(ctx context.Context, fn func(repository.Tx) error) error {
	s.mu.Lock()
	snapshot := s.data.clone()
	s.mu.Unlock()
	err := fn(snapshot)
	s.reads++
	if s.reads == 1 {
		close(s.sessionRead)
		<-s.continueAuth
	}
	return err
}

func TestAuthenticateDoesNotOutliveConcurrentRevocation(t *testing.T) {
	now := time.Date(2026, 8, 27, 13, 0, 0, 0, time.UTC)
	base := newFakeStore()
	token := "private-session-token"
	base.data.users["user-auth"] = domain.User{ID: "user-auth", SiteID: "site-1", Role: domain.RoleOperator, Active: true}
	base.data.sessions["session-auth"] = domain.Session{ID: "session-auth", UserID: "user-auth", TokenHash: tokenHash(token), ExpiresAt: now.Add(time.Hour)}
	store := &splitAuthStore{fakeStore: base, sessionRead: make(chan struct{}), continueAuth: make(chan struct{})}
	service := NewAuthService(store, time.Hour, func() time.Time { return now })
	result := make(chan error, 1)
	go func() { _, err := service.Authenticate(context.Background(), token); result <- err }()
	<-store.sessionRead
	if err := service.Logout(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	close(store.continueAuth)
	if err := <-result; !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("authentication after revocation returned %v", err)
	}
}
