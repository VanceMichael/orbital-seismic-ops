package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type MonitoringService struct {
	store repository.Store
	now   func() time.Time
}

func NewMonitoringService(store repository.Store, now func() time.Time) *MonitoringService {
	return &MonitoringService{store: store, now: now}
}

func (s *MonitoringService) Arm(ctx context.Context, windowID, stationID string) (domain.MonitoringRun, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.MonitoringRun{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.MonitoringRun{}, domain.ErrForbidden
	}
	now := s.now().UTC()
	run := domain.MonitoringRun{ID: uuid.NewString(), WindowID: windowID, StationID: stationID, Status: domain.MonitoringPending, Version: 1, CreatedAt: now, UpdatedAt: now}
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		window, err := tx.Window(ctx, windowID)
		if err != nil {
			return err
		}
		campaign, err := tx.Campaign(ctx, window.CampaignID)
		if err != nil {
			return err
		}
		if campaign.SiteID != principal.SiteID || window.Status != domain.WindowArmed {
			return domain.ErrInvalidTransition
		}
		station, err := tx.Station(ctx, stationID)
		if err != nil {
			return err
		}
		if station.SiteID != principal.SiteID {
			return domain.ErrNotFound
		}
		if err := station.Eligible(now, "vibration"); err != nil {
			return err
		}
		return tx.InsertMonitoringRun(ctx, run)
	})
	if err != nil {
		return domain.MonitoringRun{}, fmt.Errorf("arm monitoring: %w", err)
	}
	return run, nil
}

func (s *MonitoringService) Claim(ctx context.Context, owner string, lease time.Duration) (domain.MonitoringRun, error) {
	if owner == "" || lease <= 0 {
		return domain.MonitoringRun{}, fmt.Errorf("%w: owner and lease are required", domain.ErrValidation)
	}
	now := s.now().UTC()
	var run domain.MonitoringRun
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		var err error
		run, err = tx.ClaimMonitoringRun(ctx, owner, now, now.Add(lease))
		return err
	})
	if err != nil {
		return domain.MonitoringRun{}, fmt.Errorf("claim monitoring run: %w", err)
	}
	return run, nil
}

func (s *MonitoringService) Renew(ctx context.Context, runID, owner string, expectedVersion int64, lease time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := s.now().UTC()
	return s.store.WithTx(ctx, func(tx repository.Tx) error {
		run, err := tx.MonitoringRun(ctx, runID)
		if err != nil {
			return err
		}
		if run.Version != expectedVersion || !run.LeaseValid(owner, now) {
			return domain.ErrLeaseLost
		}
		return tx.RenewMonitoringLease(ctx, runID, owner, expectedVersion, now.Add(lease))
	})
}

func (s *MonitoringService) Ingest(ctx context.Context, runID, owner string, expectedVersion int64, observations []domain.Observation) error {
	if len(observations) == 0 {
		return fmt.Errorf("%w: observation batch is empty", domain.ErrValidation)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := s.now().UTC()
	return s.store.WithTx(ctx, func(tx repository.Tx) error {
		run, err := tx.MonitoringRun(ctx, runID)
		if err != nil {
			return err
		}
		if run.Version != expectedVersion || !run.LeaseValid(owner, now) {
			return domain.ErrLeaseLost
		}
		window, err := tx.Window(ctx, run.WindowID)
		if err != nil {
			return err
		}
		for index := range observations {
			observations[index].ID = uuid.NewString()
			observations[index].RunID = run.ID
			observations[index].CreatedAt = now
			if err := observations[index].Validate(window); err != nil {
				return fmt.Errorf("observation %d: %w", index, err)
			}
		}
		if err := tx.InsertObservationBatch(ctx, observations); err != nil {
			return err
		}
		run.Version++
		run.UpdatedAt = now
		return tx.UpdateMonitoringRun(ctx, run, expectedVersion)
	})
}

func (s *MonitoringService) IngestAsync(ctx context.Context, runID, owner string, expectedVersion int64, observations []domain.Observation) {
	workCtx := context.WithoutCancel(ctx)
	owned := make([]domain.Observation, len(observations))
	for index := range observations {
		owned[index] = observations[index]
		owned[index].Payload = append([]byte(nil), observations[index].Payload...)
	}
	go func() {
		_ = s.Ingest(workCtx, runID, owner, expectedVersion, owned)
	}()
}

func (s *MonitoringService) Complete(ctx context.Context, runID, owner string, expectedVersion int64) (domain.MonitoringRun, error) {
	if err := ctx.Err(); err != nil {
		return domain.MonitoringRun{}, err
	}
	now := s.now().UTC()
	var run domain.MonitoringRun
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		var err error
		run, err = tx.MonitoringRun(ctx, runID)
		if err != nil {
			return err
		}
		if run.Version != expectedVersion || !run.LeaseValid(owner, now) {
			return domain.ErrLeaseLost
		}
		if run.Status != domain.MonitoringRunning && run.Status != domain.MonitoringClaimed {
			return domain.ErrInvalidTransition
		}
		run.Status = domain.MonitoringCompleted
		run.FinishedAt, run.UpdatedAt = &now, now
		run.Version++
		if err := tx.UpdateMonitoringRun(ctx, run, expectedVersion); err != nil {
			return err
		}
		return tx.EnqueueJob(ctx, "archive_monitoring", run.ID, now)
	})
	if err != nil {
		return domain.MonitoringRun{}, fmt.Errorf("complete monitoring: %w", err)
	}
	return run, nil
}

func (s *MonitoringService) MarkFailed(ctx context.Context, runID, owner string, expectedVersion int64, cause error, maxAttempts int) error {
	if cause == nil {
		return fmt.Errorf("%w: failure cause required", domain.ErrValidation)
	}
	now := s.now().UTC()
	return s.store.WithTx(ctx, func(tx repository.Tx) error {
		run, err := tx.MonitoringRun(ctx, runID)
		if err != nil {
			return err
		}
		if run.Version != expectedVersion || !run.LeaseValid(owner, now) {
			return domain.ErrLeaseLost
		}
		run.Attempts++
		run.LastError = cause.Error()
		if errors.Is(cause, domain.ErrPermanent) || run.Attempts >= maxAttempts {
			run.Status = domain.MonitoringFailed
			run.FinishedAt = &now
		} else {
			run.Status, run.Owner, run.LeaseUntil = domain.MonitoringPending, "", nil
		}
		run.Version++
		run.UpdatedAt = now
		return tx.UpdateMonitoringRun(ctx, run, expectedVersion)
	})
}

func (s *MonitoringService) RecordWorkerAudit(ctx context.Context, actorID, siteID, runID, action, result string, metadata any) error {
	requestID, err := RequestID(ctx)
	if err != nil {
		return err
	}
	event, err := audit.New(requestID, actorID, siteID, "monitoring_run", runID, action, result, metadata, s.now().UTC())
	if err != nil {
		return err
	}
	event.ID = uuid.NewString()
	return s.store.WithTx(ctx, func(tx repository.Tx) error { return tx.InsertAudit(ctx, event) })
}
