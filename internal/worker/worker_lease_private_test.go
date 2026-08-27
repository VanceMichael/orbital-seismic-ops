package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func TestRunnerDoesNotCompleteReclaimedLease(t *testing.T) {
	now := time.Date(2026, 8, 27, 10, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	store.jobs[41] = pendingJob(41, "lease-sensitive", "sensor-41", now)
	runner := newTestRunner(store, now, 3)
	runner.Register("lease-sensitive", func(_ context.Context, job domain.BackgroundJob) error {
		// Another worker reclaims the lease before the stale completion write.
		current := store.jobs[job.ID]
		current.Owner = "worker-new-owner"
		current.LeaseUntil = timePointer(now.Add(time.Minute))
		store.jobs[job.ID] = current
		return nil
	})

	err := runner.step(context.Background())
	if !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("stale completion error = %v, want lease lost", err)
	}
	if got := store.jobs[41]; got.Status == domain.JobCompleted {
		t.Fatalf("expired lease was marked completed: %+v", got)
	}
}
