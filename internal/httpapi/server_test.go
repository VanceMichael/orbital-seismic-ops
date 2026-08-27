package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

type apiTestStore struct {
	repository.Store
	mu      sync.Mutex
	tx      *apiTestTx
	pingErr error
}

type apiTestTx struct {
	repository.Tx
	users       map[string]domain.User
	sessions    map[string]domain.Session
	anomalies   []domain.Anomaly
	lastList    repository.AnomalyListQuery
	listFailure error
}

func newAPITestStore(t *testing.T, now time.Time) *apiTestStore {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("tower-safe"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user := domain.User{
		ID: "user-1", Email: "engineer@example.test", PasswordHash: string(hash),
		Role: domain.RoleEngineer, SiteID: "site-1", Active: true, CreatedAt: now,
	}
	return &apiTestStore{tx: &apiTestTx{
		users: map[string]domain.User{user.ID: user}, sessions: make(map[string]domain.Session),
	}}
}

func (s *apiTestStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(s.tx)
}

func (s *apiTestStore) Read(ctx context.Context, fn func(repository.Tx) error) error {
	return s.WithTx(ctx, fn)
}

func (s *apiTestStore) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.pingErr
}

func (s *apiTestStore) Migrate(context.Context) error { return nil }
func (s *apiTestStore) Close()                        {}

func (tx *apiTestTx) UserByEmail(_ context.Context, email string) (domain.User, error) {
	for _, user := range tx.users {
		if user.Email == email {
			return user, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}

func (tx *apiTestTx) UserByID(_ context.Context, id string) (domain.User, error) {
	user, ok := tx.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return user, nil
}

func (tx *apiTestTx) InsertSession(_ context.Context, session domain.Session) error {
	tx.sessions[session.ID] = session
	return nil
}

func (tx *apiTestTx) SessionByTokenHash(_ context.Context, hash string) (domain.Session, error) {
	for _, session := range tx.sessions {
		if session.TokenHash == hash {
			return session, nil
		}
	}
	return domain.Session{}, domain.ErrNotFound
}

func (tx *apiTestTx) RevokeSession(_ context.Context, id string, at time.Time) error {
	session, ok := tx.sessions[id]
	if !ok {
		return domain.ErrNotFound
	}
	session.RevokedAt = &at
	tx.sessions[id] = session
	return nil
}

func (tx *apiTestTx) ListAnomalies(_ context.Context, query repository.AnomalyListQuery) ([]domain.Anomaly, error) {
	tx.lastList = query
	if tx.listFailure != nil {
		return nil, tx.listFailure
	}
	return append([]domain.Anomaly(nil), tx.anomalies...), nil
}

func newAPIHandler(t *testing.T, store *apiTestStore, now time.Time) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	auth := service.NewAuthService(store, time.Hour, func() time.Time { return now })
	return New(Services{
		Auth:        auth,
		Campaigns:   service.NewCampaignService(store, func() time.Time { return now }),
		Calibration: service.NewCalibrationService(store, func() time.Time { return now }),
		Monitoring:  service.NewMonitoringService(store, func() time.Time { return now }),
		Anomalies:   service.NewAnomalyService(store, func() time.Time { return now }),
	}, store, logger)
}

func performRequest(handler http.Handler, method, target, token string, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("X-Request-ID", "contract-request-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func loginToken(t *testing.T, handler http.Handler) string {
	t.Helper()
	recorder := performRequest(handler, http.MethodPost, "/v1/sessions", "", []byte(`{"email":"engineer@example.test","password":"tower-safe"}`))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("login status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var result service.LoginResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Token == "" {
		t.Fatal("login token is empty")
	}
	if result.User.PasswordHash != "" {
		t.Fatal("password hash appeared in HTTP response")
	}
	return result.Token
}

func TestHealthEndpointsArePublicAndReadyChecksDependency(t *testing.T) {
	now := time.Date(2026, 8, 26, 14, 0, 0, 0, time.UTC)
	store := newAPITestStore(t, now)
	handler := newAPIHandler(t, store, now)

	live := performRequest(handler, http.MethodGet, "/health/live", "", nil)
	if live.Code != http.StatusOK || live.Header().Get("X-Request-ID") != "contract-request-1" {
		t.Fatalf("live response = %d headers=%v", live.Code, live.Header())
	}
	ready := performRequest(handler, http.MethodGet, "/health/ready", "", nil)
	if ready.Code != http.StatusOK || !bytes.Contains(ready.Body.Bytes(), []byte(`"ready"`)) {
		t.Fatalf("ready response = %d %s", ready.Code, ready.Body.String())
	}

	store.pingErr = errors.New("database unavailable")
	unready := performRequest(handler, http.MethodGet, "/health/ready", "", nil)
	if unready.Code != http.StatusInternalServerError {
		t.Fatalf("unready status = %d", unready.Code)
	}
	if bytes.Contains(unready.Body.Bytes(), []byte("database unavailable")) {
		t.Fatalf("dependency detail leaked: %s", unready.Body.String())
	}
}

func TestProtectedRouteRequiresValidSession(t *testing.T) {
	now := time.Date(2026, 8, 26, 14, 0, 0, 0, time.UTC)
	store := newAPITestStore(t, now)
	handler := newAPIHandler(t, store, now)

	response := performRequest(handler, http.MethodGet, "/v1/anomalies", "", nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d", response.Code)
	}
	var body map[string]map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"]["code"] != "unauthorized" {
		t.Fatalf("unauthorized body = %#v", body)
	}
}

func TestLoginListAndLogoutHTTPFlow(t *testing.T) {
	now := time.Date(2026, 8, 26, 14, 0, 0, 0, time.UTC)
	store := newAPITestStore(t, now)
	store.tx.anomalies = []domain.Anomaly{
		{ID: "anomaly-2", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-time.Minute)},
		{ID: "anomaly-1", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-2 * time.Minute)},
	}
	handler := newAPIHandler(t, store, now)
	token := loginToken(t, handler)

	list := performRequest(handler, http.MethodGet, "/v1/anomalies?status=open&severity=high&limit=1", token, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", list.Code, list.Body.String())
	}
	var page service.AnomalyPage
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "anomaly-2" || page.NextCursor == "" {
		t.Fatalf("list page = %+v", page)
	}
	query := store.tx.lastList
	if query.SiteID != "site-1" || query.Status != domain.AnomalyOpen || query.Severity != domain.SeverityHigh || query.Limit != 2 {
		t.Fatalf("repository query = %+v", query)
	}

	logout := performRequest(handler, http.MethodDelete, "/v1/sessions/current", token, nil)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d body=%s", logout.Code, logout.Body.String())
	}
	rejected := performRequest(handler, http.MethodGet, "/v1/anomalies", token, nil)
	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d", rejected.Code)
	}
}

func TestListRejectsMalformedQueryAndRepositoryFailure(t *testing.T) {
	now := time.Date(2026, 8, 26, 14, 0, 0, 0, time.UTC)
	store := newAPITestStore(t, now)
	handler := newAPIHandler(t, store, now)
	token := loginToken(t, handler)

	for _, target := range []string{
		"/v1/anomalies?limit=not-a-number",
		"/v1/anomalies?limit=101",
		"/v1/anomalies?status=unknown",
		"/v1/anomalies?severity=extreme",
		"/v1/anomalies?cursor=invalid!",
	} {
		response := performRequest(handler, http.MethodGet, target, token, nil)
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d body=%s", target, response.Code, response.Body.String())
		}
	}

	store.tx.listFailure = context.DeadlineExceeded
	response := performRequest(handler, http.MethodGet, "/v1/anomalies", token, nil)
	if response.Code != http.StatusGatewayTimeout {
		t.Fatalf("repository deadline status = %d body=%s", response.Code, response.Body.String())
	}
}

func TestLoginRejectsUnknownFieldsAndBadCredentials(t *testing.T) {
	now := time.Date(2026, 8, 26, 14, 0, 0, 0, time.UTC)
	store := newAPITestStore(t, now)
	handler := newAPIHandler(t, store, now)

	unknown := performRequest(handler, http.MethodPost, "/v1/sessions", "", []byte(`{"email":"engineer@example.test","password":"tower-safe","admin":true}`))
	if unknown.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown field status = %d", unknown.Code)
	}
	wrong := performRequest(handler, http.MethodPost, "/v1/sessions", "", []byte(`{"email":"engineer@example.test","password":"wrong"}`))
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("bad password status = %d", wrong.Code)
	}
}
