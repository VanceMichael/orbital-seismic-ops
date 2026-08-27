package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

func TestRequestIDKeepsCallerID(t *testing.T) {
	var contextID string
	next := http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		contextID, _ = service.RequestID(request.Context())
		response.WriteHeader(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	request.Header.Set("X-Request-ID", "edge-request-19")
	recorder := httptest.NewRecorder()

	RequestID(next).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder.Header().Get("X-Request-ID") != "edge-request-19" {
		t.Fatalf("response request ID = %q", recorder.Header().Get("X-Request-ID"))
	}
	if contextID != "edge-request-19" {
		t.Fatalf("context request ID = %q", contextID)
	}
}

func TestRequestIDGeneratesMissingID(t *testing.T) {
	var contextID string
	next := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		contextID, _ = service.RequestID(request.Context())
	})
	recorder := httptest.NewRecorder()
	RequestID(next).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	responseID := recorder.Header().Get("X-Request-ID")
	if responseID == "" || contextID == "" || responseID != contextID {
		t.Fatalf("generated IDs differ: response=%q context=%q", responseID, contextID)
	}
}

func TestChainRunsMiddlewareInDeclaredOrder(t *testing.T) {
	var events []string
	wrap := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				events = append(events, name+" before")
				next.ServeHTTP(response, request)
				events = append(events, name+" after")
			})
		}
	}
	handler := Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		events = append(events, "handler")
	}), wrap("outer"), wrap("inner"))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	want := "outer before,inner before,handler,inner after,outer after"
	if got := strings.Join(events, ","); got != want {
		t.Fatalf("order = %q, want %q", got, want)
	}
}

func TestRecoverConvertsPanicToJSON(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := Recover(logger)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("sensor stream corrupted")
	}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/observations", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
	}
	var body map[string]map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if body["error"]["code"] != "internal_error" {
		t.Fatalf("body = %#v", body)
	}
	if !strings.Contains(logs.String(), "panic recovered") || !strings.Contains(logs.String(), "sensor stream corrupted") {
		t.Fatalf("panic was not logged: %s", logs.String())
	}
}

func TestLogCapturesStatusBytesAndRequestIdentity(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	next := http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusAccepted)
		_, _ = response.Write([]byte("queued"))
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/anomalies/a/claim", nil)
	request = request.WithContext(service.WithRequestID(request.Context(), "request-log-8"))

	Log(logger)(next).ServeHTTP(httptest.NewRecorder(), request)

	entry := logs.String()
	for _, fragment := range []string{`"method":"POST"`, `"path":"/v1/anomalies/a/claim"`, `"status":202`, `"bytes":6`, `"request_id":"request-log-8"`} {
		if !strings.Contains(entry, fragment) {
			t.Fatalf("log missing %s: %s", fragment, entry)
		}
	}
}

func TestStatusWriterKeepsFirstCommittedStatus(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := &statusWriter{ResponseWriter: recorder, status: http.StatusOK}
	writer.WriteHeader(http.StatusAccepted)
	writer.WriteHeader(http.StatusInternalServerError)
	_, _ = writer.Write([]byte("queued"))

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("wire status = %d", recorder.Code)
	}
	if writer.status != http.StatusAccepted {
		t.Fatalf("logged status = %d", writer.status)
	}
	if writer.bytes != len("queued") {
		t.Fatalf("logged bytes = %d", writer.bytes)
	}
}

func TestBearerTokenParsing(t *testing.T) {
	tests := []struct {
		header string
		want   string
	}{
		{header: "Bearer token-value", want: "token-value"},
		{header: "bearer token-value", want: "token-value"},
		{header: "  BEARER   token-value  ", want: "token-value"},
		{header: "Basic token-value", want: ""},
		{header: "Bearer", want: ""},
		{header: "Bearer one two", want: ""},
		{header: "", want: ""},
	}
	for _, test := range tests {
		if got := bearerToken(test.header); got != test.want {
			t.Fatalf("bearerToken(%q) = %q, want %q", test.header, got, test.want)
		}
	}
}

func TestRequestIDPreservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	var observed error
	RequestID(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		observed = request.Context().Err()
	})).ServeHTTP(httptest.NewRecorder(), request)
	if observed != context.Canceled {
		t.Fatalf("context error = %v", observed)
	}
}
