package middleware

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

func RequireAuth(auth *service.AuthService, publicPaths map[string]bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if publicPaths[request.URL.Path] {
				next.ServeHTTP(response, request)
				return
			}
			token := bearerToken(request.Header.Get("Authorization"))
			principal, err := auth.Authenticate(request.Context(), token)
			if err != nil {
				status, code := http.StatusUnauthorized, "unauthorized"
				if errors.Is(err, domain.ErrExpired) {
					code = "session_expired"
				}
				response.Header().Set("Content-Type", "application/json")
				response.WriteHeader(status)
				_ = json.NewEncoder(response).Encode(map[string]any{"error": map[string]string{"code": code, "message": "authentication required"}})
				return
			}
			ctx := service.WithPrincipal(request.Context(), principal)
			next.ServeHTTP(response, request.WithContext(ctx))
		})
	}
}

func bearerToken(header string) string {
	parts := strings.Fields(header)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	return ""
}
