package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type archiveFailureStore struct {
	*fakeStore
	failure error
}

func (s *archiveFailureStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	return s.fakeStore.WithTx(ctx, func(tx repository.Tx) error {
		return fn(&archiveFailureTx{Tx: tx, failure: s.failure})
	})
}

type archiveFailureTx struct {
	repository.Tx
	failure error
}

func (tx *archiveFailureTx) EnqueueJob(context.Context, string, string, time.Time) error {
	return tx.failure
}

func TestMonitoringArchiveFailureRollsBackCompletion(t *testing.T) {
	now := time.Date(2026, 8, 27, 11, 0, 0, 0, time.UTC)
	base, _ := monitoringFixture(now)
	store := &archiveFailureStore{fakeStore: base, failure: errors.New("archive queue unavailable")}
	service := NewMonitoringService(store, func() time.Time { return now })
	lease := now.Add(time.Minute)
	store.data.monitoring["run-private"] = domain.MonitoringRun{ID: "run-private", Status: domain.MonitoringRunning, Owner: "worker-a", LeaseUntil: &lease, Version: 7}

	if _, err := service.Complete(context.Background(), "run-private", "worker-a", 7); err == nil {
		t.Fatal("expected archive enqueue failure")
	}
	got := store.data.monitoring["run-private"]
	if got.Status != domain.MonitoringRunning || got.Version != 7 || got.FinishedAt != nil {
		t.Fatalf("monitoring completion leaked after archive failure: %+v", got)
	}
	if len(store.data.jobs) != 0 {
		t.Fatalf("failed archive enqueue left jobs: %+v", store.data.jobs)
	}
}
