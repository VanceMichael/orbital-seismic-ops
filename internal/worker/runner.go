package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type Processor func(context.Context, domain.BackgroundJob) error

type Runner struct {
	store       repository.Store
	logger      *slog.Logger
	owner       string
	poll        time.Duration
	lease       time.Duration
	maxAttempts int
	processors  map[string]Processor
	now         func() time.Time
}

func New(store repository.Store, logger *slog.Logger, poll, lease time.Duration, maxAttempts int) *Runner {
	runner := &Runner{
		store: store, logger: logger, owner: "worker-" + uuid.NewString(), poll: poll, lease: lease,
		maxAttempts: maxAttempts, processors: make(map[string]Processor), now: time.Now,
	}
	runner.Register("archive_monitoring", runner.archiveMonitoring)
	runner.Register("notify_anomaly", runner.notifyAnomaly)
	return runner
}

func (r *Runner) Register(kind string, processor Processor) {
	if kind == "" || processor == nil {
		panic("worker processor kind and function are required")
	}
	if _, exists := r.processors[kind]; exists {
		panic("worker processor already registered: " + kind)
	}
	r.processors[kind] = processor
}

func (r *Runner) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.poll)
	defer ticker.Stop()
	for {
		if err := r.step(ctx); err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, context.Canceled) {
			r.logger.ErrorContext(ctx, "worker iteration failed", "error", err, "owner", r.owner)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *Runner) step(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := r.now().UTC()
	var job domain.BackgroundJob
	err := r.store.WithTx(ctx, func(tx repository.Tx) error {
		var err error
		job, err = tx.ClaimJob(ctx, r.owner, now, now.Add(r.lease))
		return err
	})
	if err != nil {
		return err
	}
	processor := r.processors[job.Kind]
	if processor == nil {
		return r.fail(ctx, job, fmt.Errorf("%w: unsupported job kind %s", domain.ErrPermanent, job.Kind))
	}
	workCtx, cancel := context.WithTimeout(ctx, r.lease)
	err = processor(workCtx, job)
	cancel()
	if err != nil {
		return r.fail(ctx, job, err)
	}
	return r.complete(ctx, job)
}

func (r *Runner) complete(ctx context.Context, job domain.BackgroundJob) error {
	err := r.store.WithTx(ctx, func(tx repository.Tx) error {
		return tx.CompleteJob(ctx, job.ID, job.Owner)
	})
	if errors.Is(err, domain.ErrLeaseLost) {
		r.logger.WarnContext(ctx, "job lease lost while completing", "job_id", job.ID, "owner", job.Owner)
		return nil
	}
	if err != nil {
		return fmt.Errorf("complete job %d: %w", job.ID, err)
	}
	return nil
}

func (r *Runner) fail(ctx context.Context, job domain.BackgroundJob, cause error) error {
	permanent := errors.Is(cause, domain.ErrPermanent) || job.Attempts >= r.maxAttempts
	delay := time.Duration(math.Pow(2, float64(min(job.Attempts, 8)))) * time.Second
	retryAt := r.now().UTC().Add(delay)
	err := r.store.WithTx(ctx, func(tx repository.Tx) error {
		return tx.FailJob(ctx, job.ID, r.owner, cause.Error(), retryAt, permanent)
	})
	if err != nil {
		return fmt.Errorf("persist failed job %d: %w", job.ID, err)
	}
	return fmt.Errorf("process job %d: %w", job.ID, cause)
}

func (r *Runner) archiveMonitoring(ctx context.Context, job domain.BackgroundJob) error {
	return r.store.Read(ctx, func(tx repository.Tx) error {
		run, err := tx.MonitoringRun(ctx, job.ObjectID)
		if err != nil {
			return err
		}
		if run.Status != domain.MonitoringCompleted {
			return fmt.Errorf("%w: monitoring run is %s", domain.ErrPermanent, run.Status)
		}
		return nil
	})
}

func (r *Runner) notifyAnomaly(ctx context.Context, job domain.BackgroundJob) error {
	return r.store.Read(ctx, func(tx repository.Tx) error {
		anomaly, err := tx.Anomaly(ctx, job.ObjectID)
		if err != nil {
			return err
		}
		if anomaly.Status == domain.AnomalyClosed {
			return fmt.Errorf("%w: closed anomaly does not need notification", domain.ErrPermanent)
		}
		r.logger.InfoContext(ctx, "anomaly notification queued", "anomaly_id", anomaly.ID, "severity", anomaly.Severity)
		return nil
	})
}
