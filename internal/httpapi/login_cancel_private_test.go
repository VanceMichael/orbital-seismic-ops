package httpapi

import (
	"context"
	"errors"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
	"net/http"
	"testing"
)

func TestLoginSessionCancellationKeepsRequestSemantics(t *testing.T) {
	err := &service.SessionPersistenceError{Cause: context.Canceled, UserID: "operator-1"}
	status, code, message := mapError(err)
	if status != 499 || code != "request_cancelled" || message != "request cancelled" {
		t.Fatalf("cancelled session persistence mapped to %d %s %s", status, code, message)
	}
	dependency := &service.SessionPersistenceError{Cause: errors.New("database unavailable"), UserID: "operator-1"}
	status, code, _ = mapError(dependency)
	if status != http.StatusInternalServerError || code != "internal_error" {
		t.Fatalf("dependency failure mapped to %d %s", status, code)
	}
}
