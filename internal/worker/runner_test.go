package worker

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type runnerStore struct {
	repository.Store
	mu        sync.Mutex
	jobs      map[int64]domain.BackgroundJob
	runs      map[string]domain.MonitoringRun
	anomalies map[string]domain.Anomaly
}

func newRunnerStore() *runnerStore {
	return &runnerStore{
		jobs:      make(map[int64]domain.BackgroundJob),
		runs:      make(map[string]domain.MonitoringRun),
		anomalies: make(map[string]domain.Anomaly),
	}
}

func (s *runnerStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(&runnerTx{store: s})
}

func (s *runnerStore) Read(ctx context.Context, fn func(repository.Tx) error) error {
	return s.WithTx(ctx, fn)
}

func (s *runnerStore) Ping(context.Context) error    { return nil }
func (s *runnerStore) Migrate(context.Context) error { return nil }
func (s *runnerStore) Close()                        {}

type runnerTx struct {
	repository.Tx
	store *runnerStore
}

func (tx *runnerTx) ClaimJob(_ context.Context, owner string, now, leaseUntil time.Time) (domain.BackgroundJob, error) {
	var selected *domain.BackgroundJob
	for id, job := range tx.store.jobs {
		eligible := job.AvailableAt.Compare(now) <= 0 && (job.Status == domain.JobPending ||
			(job.Status == domain.JobClaimed && job.LeaseUntil != nil && job.LeaseUntil.Compare(now) <= 0))
		if !eligible {
			continue
		}
		if selected == nil || job.ID < selected.ID {
			copyJob := job
			copyJob.ID = id
			selected = &copyJob
		}
	}
	if selected == nil {
		return domain.BackgroundJob{}, domain.ErrNotFound
	}
	selected.Status = domain.JobClaimed
	selected.Owner = owner
	selected.LeaseUntil = timePointer(leaseUntil)
	selected.Attempts++
	selected.UpdatedAt = now
	tx.store.jobs[selected.ID] = *selected
	return *selected, nil
}

func (tx *runnerTx) CompleteJob(_ context.Context, id int64, owner string) error {
	job, ok := tx.store.jobs[id]
	if !ok || job.Status != domain.JobClaimed || job.Owner != owner {
		return domain.ErrLeaseLost
	}
	job.Status = domain.JobCompleted
	job.Owner = ""
	job.LeaseUntil = nil
	tx.store.jobs[id] = job
	return nil
}

func (tx *runnerTx) FailJob(_ context.Context, id int64, owner, message string, retryAt time.Time, permanent bool) error {
	job, ok := tx.store.jobs[id]
	if !ok || job.Status != domain.JobClaimed || job.Owner != owner {
		return domain.ErrLeaseLost
	}
	job.Status = domain.JobPending
	if permanent {
		job.Status = domain.JobFailed
	}
	job.Owner = ""
	job.LeaseUntil = nil
	job.LastError = message
	job.AvailableAt = retryAt
	tx.store.jobs[id] = job
	return nil
}

func (tx *runnerTx) MonitoringRun(_ context.Context, id string) (domain.MonitoringRun, error) {
	run, ok := tx.store.runs[id]
	if !ok {
		return domain.MonitoringRun{}, domain.ErrNotFound
	}
	return run, nil
}

func (tx *runnerTx) Anomaly(_ context.Context, id string) (domain.Anomaly, error) {
	anomaly, ok := tx.store.anomalies[id]
	if !ok {
		return domain.Anomaly{}, domain.ErrNotFound
	}
	return anomaly, nil
}

func timePointer(value time.Time) *time.Time { return &value }

func newTestRunner(store *runnerStore, now time.Time, maxAttempts int) *Runner {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	runner := New(store, logger, time.Millisecond, 50*time.Millisecond, maxAttempts)
	runner.owner = "worker-test"
	runner.now = func() time.Time { return now }
	return runner
}

func pendingJob(id int64, kind, objectID string, now time.Time) domain.BackgroundJob {
	return domain.BackgroundJob{
		ID: id, Kind: kind, ObjectID: objectID, Status: domain.JobPending,
		AvailableAt: now, CreatedAt: now, UpdatedAt: now,
	}
}

func TestStepCompletesSuccessfulJob(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	store.jobs[1] = pendingJob(1, "custom", "object-1", now)
	runner := newTestRunner(store, now, 5)
	var processed domain.BackgroundJob
	runner.Register("custom", func(_ context.Context, job domain.BackgroundJob) error {
		processed = job
		return nil
	})

	if err := runner.step(context.Background()); err != nil {
		t.Fatalf("step: %v", err)
	}
	if processed.ID != 1 || processed.Status != domain.JobClaimed || processed.Owner != "worker-test" {
		t.Fatalf("processor received invalid claim: %+v", processed)
	}
	persisted := store.jobs[1]
	if persisted.Status != domain.JobCompleted || persisted.Owner != "" || persisted.LeaseUntil != nil {
		t.Fatalf("job was not completed: %+v", persisted)
	}
	if persisted.Attempts != 1 {
		t.Fatalf("attempts = %d", persisted.Attempts)
	}
}

func TestStepSchedulesTransientFailureWithBackoff(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	store.jobs[2] = pendingJob(2, "transient", "object-2", now)
	runner := newTestRunner(store, now, 5)
	dependencyFailure := errors.New("notification gateway unavailable")
	runner.Register("transient", func(context.Context, domain.BackgroundJob) error {
		return dependencyFailure
	})

	err := runner.step(context.Background())
	if !errors.Is(err, dependencyFailure) {
		t.Fatalf("step error = %v", err)
	}
	persisted := store.jobs[2]
	if persisted.Status != domain.JobPending || persisted.Owner != "" || persisted.LeaseUntil != nil {
		t.Fatalf("transient job lifecycle = %+v", persisted)
	}
	if persisted.LastError != dependencyFailure.Error() {
		t.Fatalf("last error = %q", persisted.LastError)
	}
	if !persisted.AvailableAt.Equal(now.Add(2 * time.Second)) {
		t.Fatalf("retry time = %s", persisted.AvailableAt)
	}
}

func TestStepPersistsPermanentFailure(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	store.jobs[3] = pendingJob(3, "permanent", "object-3", now)
	runner := newTestRunner(store, now, 5)
	runner.Register("permanent", func(context.Context, domain.BackgroundJob) error {
		return errors.Join(domain.ErrPermanent, errors.New("payload cannot be delivered"))
	})

	err := runner.step(context.Background())
	if !errors.Is(err, domain.ErrPermanent) {
		t.Fatalf("step error = %v", err)
	}
	if persisted := store.jobs[3]; persisted.Status != domain.JobFailed || persisted.LastError == "" {
		t.Fatalf("permanent failure not persisted: %+v", persisted)
	}
}

func TestStepStopsRetryingAtAttemptLimit(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	job := pendingJob(4, "limited", "object-4", now)
	job.Attempts = 2
	store.jobs[4] = job
	runner := newTestRunner(store, now, 3)
	runner.Register("limited", func(context.Context, domain.BackgroundJob) error {
		return errors.New("still unavailable")
	})

	if err := runner.step(context.Background()); err == nil {
		t.Fatal("expected processor failure")
	}
	persisted := store.jobs[4]
	if persisted.Attempts != 3 || persisted.Status != domain.JobFailed {
		t.Fatalf("attempt limit not enforced: %+v", persisted)
	}
}

func TestStepRejectsUnsupportedJobPermanently(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	store.jobs[5] = pendingJob(5, "unknown_kind", "object-5", now)
	runner := newTestRunner(store, now, 5)

	err := runner.step(context.Background())
	if !errors.Is(err, domain.ErrPermanent) {
		t.Fatalf("unsupported job error = %v", err)
	}
	persisted := store.jobs[5]
	if persisted.Status != domain.JobFailed || persisted.LastError == "" {
		t.Fatalf("unsupported job not made permanent: %+v", persisted)
	}
}

func TestStepBoundsProcessorByLease(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	store.jobs[6] = pendingJob(6, "slow", "object-6", now)
	runner := newTestRunner(store, now, 5)
	runner.lease = 5 * time.Millisecond
	var observed error
	runner.Register("slow", func(ctx context.Context, _ domain.BackgroundJob) error {
		<-ctx.Done()
		observed = ctx.Err()
		return ctx.Err()
	})

	err := runner.step(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(observed, context.DeadlineExceeded) {
		t.Fatalf("deadline was not propagated: step=%v processor=%v", err, observed)
	}
	persisted := store.jobs[6]
	if persisted.Status != domain.JobPending || persisted.LastError != context.DeadlineExceeded.Error() {
		t.Fatalf("timed-out job not retryable: %+v", persisted)
	}
}

func TestRunStopsOnContextCancellation(t *testing.T) {
	now := time.Date(2026, 8, 27, 3, 0, 0, 0, time.UTC)
	store := newRunnerStore()
	runner := newTestRunner(store, now, 5)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("runner did not stop after cancellation")
	}
}

func TestArchiveMonitoringRequiresCompletedRun(t *testing.T) {
	store := newRunnerStore()
	runner := newTestRunner(store, time.Now(), 5)
	store.runs["run-complete"] = domain.MonitoringRun{ID: "run-complete", Status: domain.MonitoringCompleted}
	store.runs["run-active"] = domain.MonitoringRun{ID: "run-active", Status: domain.MonitoringRunning}

	if err := runner.archiveMonitoring(context.Background(), domain.BackgroundJob{ObjectID: "run-complete"}); err != nil {
		t.Fatalf("archive completed run: %v", err)
	}
	err := runner.archiveMonitoring(context.Background(), domain.BackgroundJob{ObjectID: "run-active"})
	if !errors.Is(err, domain.ErrPermanent) {
		t.Fatalf("active run should be permanent failure: %v", err)
	}
	if err := runner.archiveMonitoring(context.Background(), domain.BackgroundJob{ObjectID: "missing"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing run error = %v", err)
	}
}

func TestNotifyAnomalyRejectsClosedState(t *testing.T) {
	store := newRunnerStore()
	runner := newTestRunner(store, time.Now(), 5)
	store.anomalies["open"] = domain.Anomaly{ID: "open", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh}
	store.anomalies["closed"] = domain.Anomaly{ID: "closed", Status: domain.AnomalyClosed, Severity: domain.SeverityLow}

	if err := runner.notifyAnomaly(context.Background(), domain.BackgroundJob{ObjectID: "open"}); err != nil {
		t.Fatalf("notify open anomaly: %v", err)
	}
	err := runner.notifyAnomaly(context.Background(), domain.BackgroundJob{ObjectID: "closed"})
	if !errors.Is(err, domain.ErrPermanent) {
		t.Fatalf("closed anomaly error = %v", err)
	}
}

func TestRegisterRejectsInvalidAndDuplicateProcessors(t *testing.T) {
	runner := newTestRunner(newRunnerStore(), time.Now(), 5)
	tests := []struct {
		name string
		call func()
	}{
		{name: "empty kind", call: func() { runner.Register("", func(context.Context, domain.BackgroundJob) error { return nil }) }},
		{name: "nil processor", call: func() { runner.Register("nil", nil) }},
		{name: "duplicate kind", call: func() {
			runner.Register("archive_monitoring", func(context.Context, domain.BackgroundJob) error { return nil })
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected panic")
				}
			}()
			test.call()
		})
	}
}
