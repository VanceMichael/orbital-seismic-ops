package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

type controlledActionTx struct {
	repository.Tx
	mu          sync.Mutex
	anomaly     domain.Anomaly
	attempted   chan struct{}
	release     chan struct{}
	committed   chan struct{}
	attemptOnce sync.Once
	commitOnce  sync.Once
	failAction  bool
	actions     atomic.Int32
	updates     atomic.Int32
	audits      atomic.Int32
}

func newControlledActionTx(block, fail bool) *controlledActionTx {
	tx := &controlledActionTx{
		anomaly: domain.Anomaly{
			ID: "anomaly-1", RunID: "run-1", Status: domain.AnomalyClaimed,
			OwnerID: "user-1", RequiredReviews: 1, CompletedReviews: 1,
			Deadline: time.Date(2026, 8, 27, 6, 0, 0, 0, time.UTC), Version: 2,
		},
		attempted: make(chan struct{}), committed: make(chan struct{}), failAction: fail,
	}
	if block {
		tx.release = make(chan struct{})
	}
	return tx
}

func (tx *controlledActionTx) Anomaly(context.Context, string) (domain.Anomaly, error) {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	return tx.anomaly, nil
}

func (tx *controlledActionTx) InsertResponseAction(context.Context, domain.ResponseAction) error {
	tx.attemptOnce.Do(func() { close(tx.attempted) })
	if tx.release != nil {
		<-tx.release
	}
	if tx.failAction {
		return fmt.Errorf("%w: response action store unavailable", domain.ErrDependency)
	}
	tx.actions.Add(1)
	return nil
}

func (tx *controlledActionTx) UpdateAnomaly(_ context.Context, anomaly domain.Anomaly, expected int64) error {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	if tx.anomaly.Version != expected {
		return domain.ErrConflict
	}
	tx.anomaly = anomaly
	tx.updates.Add(1)
	return nil
}

func (tx *controlledActionTx) InsertAudit(context.Context, audit.Event) error {
	tx.audits.Add(1)
	tx.commitOnce.Do(func() { close(tx.committed) })
	return nil
}

func actionRequest(body []byte, token string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/v1/anomalies/anomaly-1/actions", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-Request-ID", "action-contract-request")
	return request
}

func TestAnomalyActionAcknowledgesOnlyAfterTransaction(t *testing.T) {
	now := time.Date(2026, 8, 27, 4, 0, 0, 0, time.UTC)
	body := []byte(`{"version":2,"kind":"isolate-payload","result":"mitigated","notes":"waveform isolated"}`)

	successStore := newAPITestStore(t, now)
	successTx := newControlledActionTx(true, false)
	successStore.tx.Tx = successTx
	successHandler := newAPIHandler(t, successStore, now)
	successToken := loginToken(t, successHandler)
	successResponse := httptest.NewRecorder()
	successDone := make(chan struct{})
	go func() {
		successHandler.ServeHTTP(successResponse, actionRequest(body, successToken))
		close(successDone)
	}()
	select {
	case <-successTx.attempted:
	case <-time.After(time.Second):
		t.Fatal("response action transaction was never attempted")
	}
	select {
	case <-successDone:
		t.Error("HTTP action returned before its transaction was allowed to commit")
	default:
	}
	close(successTx.release)
	select {
	case <-successDone:
	case <-time.After(time.Second):
		t.Fatal("HTTP action did not return after transaction commit")
	}
	if successResponse.Code != http.StatusOK {
		t.Fatalf("successful action status = %d, body=%s", successResponse.Code, successResponse.Body.String())
	}
	var updated domain.Anomaly
	if err := json.Unmarshal(successResponse.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated anomaly: %v; body=%s", err, successResponse.Body.String())
	}
	if updated.Status != domain.AnomalyResolved || updated.Version != 3 {
		t.Errorf("response did not contain committed anomaly: %+v", updated)
	}
	if successTx.actions.Load() != 1 || successTx.updates.Load() != 1 || successTx.audits.Load() != 1 {
		t.Errorf("transaction records = actions:%d updates:%d audits:%d", successTx.actions.Load(), successTx.updates.Load(), successTx.audits.Load())
	}

	failureStore := newAPITestStore(t, now)
	failureTx := newControlledActionTx(false, true)
	failureStore.tx.Tx = failureTx
	failureHandler := newAPIHandler(t, failureStore, now)
	failureToken := loginToken(t, failureHandler)
	failureResponse := performRequest(failureHandler, http.MethodPost, "/v1/anomalies/anomaly-1/actions", failureToken, body)
	select {
	case <-failureTx.attempted:
	case <-time.After(time.Second):
		t.Error("failing response action was never attempted")
	}
	if failureResponse.Code != http.StatusInternalServerError {
		t.Errorf("persistence failure status = %d, want %d; body=%s", failureResponse.Code, http.StatusInternalServerError, failureResponse.Body.String())
	}
	if failureTx.updates.Load() != 0 || failureTx.audits.Load() != 0 {
		t.Errorf("failed action leaked later writes: updates=%d audits=%d", failureTx.updates.Load(), failureTx.audits.Load())
	}

	cancelledStore := newAPITestStore(t, now)
	cancelledTx := newControlledActionTx(false, false)
	cancelledStore.tx.Tx = cancelledTx
	api := &API{services: Services{Anomalies: service.NewAnomalyService(cancelledStore, func() time.Time { return now })}}
	request := httptest.NewRequest(http.MethodPost, "/v1/anomalies/anomaly-1/actions", bytes.NewReader(body))
	request.SetPathValue("id", "anomaly-1")
	ctx := service.WithPrincipal(request.Context(), service.Principal{UserID: "user-1", SiteID: "site-1", Role: domain.RoleOperator})
	ctx = service.WithRequestID(ctx, "cancelled-action")
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	cancelledResponse := httptest.NewRecorder()
	api.recordAction(cancelledResponse, request.WithContext(ctx))
	select {
	case <-cancelledTx.attempted:
		t.Error("cancelled request continued into the action transaction")
	case <-time.After(100 * time.Millisecond):
	}
	if cancelledResponse.Code != 499 {
		t.Errorf("cancelled action status = %d, want 499; body=%s", cancelledResponse.Code, cancelledResponse.Body.String())
	}
}
