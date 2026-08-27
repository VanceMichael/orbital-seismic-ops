package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

type rejectingObservationTx struct {
	repository.Tx
	now       time.Time
	attempted chan struct{}
	once      sync.Once
	updated   atomic.Bool
}

func (tx *rejectingObservationTx) MonitoringRun(context.Context, string) (domain.MonitoringRun, error) {
	leaseUntil := tx.now.Add(time.Minute)
	return domain.MonitoringRun{
		ID: "run-1", WindowID: "window-1", Status: domain.MonitoringClaimed,
		Owner: "worker-a", LeaseUntil: &leaseUntil, Version: 2,
	}, nil
}

func (tx *rejectingObservationTx) Window(context.Context, string) (domain.LaunchWindow, error) {
	return domain.LaunchWindow{
		ID: "window-1", StartsAt: tx.now.Add(-time.Minute), EndsAt: tx.now.Add(time.Minute),
	}, nil
}

func (tx *rejectingObservationTx) InsertObservationBatch(context.Context, []domain.Observation) error {
	tx.once.Do(func() { close(tx.attempted) })
	return fmt.Errorf("%w: observation storage unavailable", domain.ErrDependency)
}

func (tx *rejectingObservationTx) UpdateMonitoringRun(context.Context, domain.MonitoringRun, int64) error {
	tx.updated.Store(true)
	return nil
}

func TestObservationUploadReportsPersistenceFailureBeforeAcknowledging(t *testing.T) {
	now := time.Date(2026, 8, 27, 4, 0, 0, 0, time.UTC)
	body := []byte(`{"owner":"worker-a","version":2,"items":[{"batch_key":"commercial-flight-17","sequence":1,"observed_at":"2026-08-27T04:00:00Z","peak_velocity":1.8,"quality":"good","payload":"d2F2ZQ=="}]}`)

	failedStore := newAPITestStore(t, now)
	failedTx := &rejectingObservationTx{now: now, attempted: make(chan struct{})}
	failedStore.tx.Tx = failedTx
	handler := newAPIHandler(t, failedStore, now)
	token := loginToken(t, handler)
	failedResponse := performRequest(handler, http.MethodPost, "/v1/monitoring-runs/run-1/observations", token, body)
	select {
	case <-failedTx.attempted:
	case <-time.After(time.Second):
		t.Error("observation persistence was never attempted")
	}
	if failedResponse.Code != http.StatusInternalServerError {
		t.Errorf("storage failure status = %d, want %d; body=%s", failedResponse.Code, http.StatusInternalServerError, failedResponse.Body.String())
	}
	if bytes.Contains(failedResponse.Body.Bytes(), []byte(`"accepted"`)) {
		t.Errorf("failed batch was acknowledged: %s", failedResponse.Body.String())
	}
	if failedTx.updated.Load() {
		t.Error("monitoring version advanced after the observation batch failed")
	}

	cancelledStore := newAPITestStore(t, now)
	cancelledTx := &rejectingObservationTx{now: now, attempted: make(chan struct{})}
	cancelledStore.tx.Tx = cancelledTx
	api := &API{services: Services{Monitoring: service.NewMonitoringService(cancelledStore, func() time.Time { return now })}}
	request := httptest.NewRequest(http.MethodPost, "/v1/monitoring-runs/run-1/observations", bytes.NewReader(body))
	request.SetPathValue("id", "run-1")
	ctx, cancel := context.WithCancel(request.Context())
	cancel()
	request = request.WithContext(service.WithRequestID(ctx, "cancelled-upload"))
	cancelledResponse := httptest.NewRecorder()
	api.ingestObservations(cancelledResponse, request)
	select {
	case <-cancelledTx.attempted:
		t.Error("cancelled upload continued into observation persistence")
	case <-time.After(100 * time.Millisecond):
	}
	if cancelledResponse.Code != 499 {
		t.Errorf("cancelled upload status = %d, want 499; body=%s", cancelledResponse.Code, cancelledResponse.Body.String())
	}
}
