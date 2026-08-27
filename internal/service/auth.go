package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type AuthService struct {
	store repository.Store
	ttl   time.Duration
	now   func() time.Time
}

type LoginResult struct {
	Token     string      `json:"token"`
	ExpiresAt time.Time   `json:"expires_at"`
	User      domain.User `json:"user"`
}

func NewAuthService(store repository.Store, ttl time.Duration, now func() time.Time) *AuthService {
	return &AuthService{store: store, ttl: ttl, now: now}
}

func (s *AuthService) Login(ctx context.Context, email, password string) (LoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || password == "" {
		return LoginResult{}, fmt.Errorf("%w: email and password are required", domain.ErrValidation)
	}
	var user domain.User
	err := s.store.Read(ctx, func(tx repository.Tx) error {
		var err error
		user, err = tx.UserByEmail(ctx, email)
		return err
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return LoginResult{}, err
	}
	if err != nil || !user.Active {
		return LoginResult{}, domain.ErrUnauthorized
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return LoginResult{}, domain.ErrUnauthorized
	}
	token, err := randomToken()
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}
	now := s.now().UTC()
	session := domain.Session{
		ID:        uuid.NewString(),
		UserID:    user.ID,
		TokenHash: tokenHash(token),
		ExpiresAt: now.Add(s.ttl),
		CreatedAt: now,
	}
	if err := s.store.WithTx(ctx, func(tx repository.Tx) error { return tx.InsertSession(ctx, session) }); err != nil {
		return LoginResult{}, &SessionPersistenceError{Cause: err, UserID: user.ID}
	}
	return LoginResult{Token: token, ExpiresAt: session.ExpiresAt, User: user}, nil
}

type SessionPersistenceError struct {
	Cause  error
	UserID string
}

func (e *SessionPersistenceError) Error() string {
	return fmt.Sprintf("persist session for user %s: %v", e.UserID, e.Cause)
}

func (e *SessionPersistenceError) Unwrap() error {
	return nil
}

func (s *AuthService) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, domain.ErrUnauthorized
	}
	var session domain.Session
	var user domain.User
	err := s.store.Read(ctx, func(tx repository.Tx) error {
		var err error
		session, err = tx.SessionByTokenHash(ctx, tokenHash(token))
		if err != nil {
			return err
		}
		if session.RevokedAt != nil {
			return domain.ErrUnauthorized
		}
		if !s.now().UTC().Before(session.ExpiresAt) {
			return domain.ErrExpired
		}
		user, err = tx.UserByID(ctx, session.UserID)
		return err
	})
	if err != nil || !user.Active {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
			errors.Is(err, domain.ErrExpired) {
			return Principal{}, err
		}
		return Principal{}, domain.ErrUnauthorized
	}
	return Principal{UserID: user.ID, SiteID: user.SiteID, Role: user.Role}, nil
}

func (s *AuthService) Logout(ctx context.Context, token string) error {
	if token == "" {
		return domain.ErrUnauthorized
	}
	return s.store.WithTx(ctx, func(tx repository.Tx) error {
		session, err := tx.SessionByTokenHash(ctx, tokenHash(token))
		if err != nil {
			return err
		}
		return tx.RevokeSession(ctx, session.ID, s.now().UTC())
	})
}

func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func tokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", hash[:])
}
