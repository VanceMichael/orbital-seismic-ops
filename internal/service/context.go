package service

import (
	"context"
	"fmt"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

type Principal struct {
	UserID string
	SiteID string
	Role   domain.Role
}

type principalKey struct{}
type requestIDKey struct{}

func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

func PrincipalFrom(ctx context.Context) (Principal, error) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	if !ok || principal.UserID == "" || principal.SiteID == "" {
		return Principal{}, domain.ErrUnauthorized
	}
	return principal, nil
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, requestID)
}

func RequestID(ctx context.Context) (string, error) {
	value, ok := ctx.Value(requestIDKey{}).(string)
	if !ok || value == "" {
		return "", fmt.Errorf("request id missing")
	}
	return value, nil
}
