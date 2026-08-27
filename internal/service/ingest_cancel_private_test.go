package service

import (
	"context"
	"errors"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	"testing"
	"time"
)

type ingestFailureStore struct {
	*fakeStore
	inserts int
}

func (s *ingestFailureStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	return s.fakeStore.WithTx(ctx, func(tx repository.Tx) error { return fn(&ingestFailureTx{Tx: tx, store: s}) })
}

type ingestFailureTx struct {
	repository.Tx
	store *ingestFailureStore
}

func (tx *ingestFailureTx) InsertObservationBatch(ctx context.Context, items []domain.Observation) error {
	tx.store.inserts++
	if tx.store.inserts == 2 {
		return errors.New("second observation unavailable")
	}
	return tx.Tx.InsertObservationBatch(ctx, items)
}

func TestObservationIngestCancellationKeepsBatchAtomic(t *testing.T) {
	now := time.Date(2026, 8, 27, 15, 0, 0, 0, time.UTC)
	base, _ := monitoringFixture(now)
	store := &ingestFailureStore{fakeStore: base}
	service := NewMonitoringService(store, func() time.Time { return now })
	lease := now.Add(time.Minute)
	store.data.monitoring["run-cancel"] = domain.MonitoringRun{ID: "run-cancel", WindowID: "window-1", Status: domain.MonitoringRunning, Owner: "worker-a", LeaseUntil: &lease, Version: 4}
	items := []domain.Observation{{BatchKey: "cancel-batch", Sequence: 1, ObservedAt: now, PeakVelocity: 1, Quality: "good", Payload: []byte("a")}, {BatchKey: "cancel-batch", Sequence: 2, ObservedAt: now, PeakVelocity: 2, Quality: "good", Payload: []byte("b")}}
	if err := service.Ingest(context.Background(), "run-cancel", "worker-a", 4, items); err == nil {
		t.Fatal("expected batch persistence failure")
	}
	if len(store.data.observations) != 0 {
		t.Fatalf("partial observations committed: %+v", store.data.observations)
	}
	if got := store.data.monitoring["run-cancel"]; got.Version != 4 {
		t.Fatalf("run version advanced without batch: %+v", got)
	}
}
