package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

func TestMapErrorPreservesPublicContract(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		status  int
		code    string
		message string
	}{
		{name: "unauthorized", err: domain.ErrUnauthorized, status: http.StatusUnauthorized, code: "unauthorized", message: "authentication required"},
		{name: "expired", err: domain.ErrExpired, status: http.StatusUnauthorized, code: "unauthorized", message: "authentication required"},
		{name: "forbidden", err: domain.ErrForbidden, status: http.StatusForbidden, code: "forbidden", message: "operation is not permitted"},
		{name: "missing", err: domain.ErrNotFound, status: http.StatusNotFound, code: "not_found", message: "resource not found"},
		{name: "conflict", err: errors.Join(errors.New("claim failed"), domain.ErrConflict), status: http.StatusConflict, code: "conflict", message: "claim failed\nconflict"},
		{name: "lease lost", err: domain.ErrLeaseLost, status: http.StatusConflict, code: "conflict", message: "lease lost"},
		{name: "validation", err: domain.ErrValidation, status: http.StatusUnprocessableEntity, code: "invalid_request", message: "validation failed"},
		{name: "transition", err: domain.ErrInvalidTransition, status: http.StatusUnprocessableEntity, code: "invalid_request", message: "invalid state transition"},
		{name: "cancelled", err: context.Canceled, status: 499, code: "request_cancelled", message: "request cancelled"},
		{name: "deadline", err: context.DeadlineExceeded, status: http.StatusGatewayTimeout, code: "deadline_exceeded", message: "request deadline exceeded"},
		{name: "internal", err: errors.New("database password leaked here"), status: http.StatusInternalServerError, code: "internal_error", message: "internal server error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, code, message := mapError(test.err)
			if status != test.status || code != test.code || message != test.message {
				t.Fatalf("mapError(%v) = (%d, %q, %q)", test.err, status, code, message)
			}
		})
	}
}

func TestWriteErrorIncludesRequestIDAndHidesInternalError(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/v1/campaigns", nil)
	request = request.WithContext(service.WithRequestID(request.Context(), "request-77"))
	recorder := httptest.NewRecorder()

	writeError(recorder, request, errors.New("postgres://admin:secret@database"))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
	}
	if strings.Contains(recorder.Body.String(), "secret") {
		t.Fatalf("internal detail leaked: %s", recorder.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "internal_error" || body.Error.RequestID != "request-77" {
		t.Fatalf("unexpected error body: %+v", body)
	}
}

func TestDecodeJSONAcceptsOneStrictObject(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Lunar Tube Scan","count":3}`))
	var input struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	if err := decodeJSON(request, &input); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if input.Name != "Lunar Tube Scan" || input.Count != 3 {
		t.Fatalf("decoded input = %+v", input)
	}
}

func TestDecodeJSONRejectsMalformedAndAmbiguousBodies(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "empty", body: ""},
		{name: "malformed", body: `{"name":`},
		{name: "unknown field", body: `{"name":"scan","extra":true}`},
		{name: "two objects", body: `{"name":"first"}{"name":"second"}`},
		{name: "trailing token", body: `{"name":"first"} true`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			var input struct {
				Name string `json:"name"`
			}
			err := decodeJSON(request, &input)
			if !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}
}

func TestWriteJSONSerializesStatusAndPayload(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeJSON(recorder, http.StatusAccepted, map[string]int{"accepted": 4})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d", recorder.Code)
	}
	if strings.TrimSpace(recorder.Body.String()) != `{"accepted":4}` {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}
