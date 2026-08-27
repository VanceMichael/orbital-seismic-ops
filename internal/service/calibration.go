package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type CalibrationService struct {
	store repository.Store
	now   func() time.Time
}

func NewCalibrationService(store repository.Store, now func() time.Time) *CalibrationService {
	return &CalibrationService{store: store, now: now}
}

func (s *CalibrationService) Begin(ctx context.Context, stationID string) (domain.CalibrationRun, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.CalibrationRun{}, err
	}
	if !principal.Role.CanCalibrate() {
		return domain.CalibrationRun{}, domain.ErrForbidden
	}
	now := s.now().UTC()
	run := domain.CalibrationRun{ID: uuid.NewString(), StationID: stationID, Status: domain.CalibrationRunning, StartedAt: &now, CreatedBy: principal.UserID, CreatedAt: now}
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		station, err := tx.Station(ctx, stationID)
		if err != nil {
			return err
		}
		if station.SiteID != principal.SiteID || station.Status == domain.StationSuspended {
			return domain.ErrForbidden
		}
		run.StationVersion = station.Version
		return tx.InsertCalibration(ctx, run)
	})
	if err != nil {
		return domain.CalibrationRun{}, fmt.Errorf("begin calibration: %w", err)
	}
	return run, nil
}

func (s *CalibrationService) Complete(ctx context.Context, run domain.CalibrationRun, passed bool, report string, validity time.Duration) (domain.SensorStation, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.SensorStation{}, err
	}
	if !principal.Role.CanCalibrate() {
		return domain.SensorStation{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.SensorStation{}, err
	}
	if report == "" || validity <= 0 {
		return domain.SensorStation{}, fmt.Errorf("%w: report and validity are required", domain.ErrValidation)
	}
	now := s.now().UTC()
	run.Report, run.FinishedAt = report, &now
	if passed {
		run.Status = domain.CalibrationPassed
	} else {
		run.Status = domain.CalibrationFailed
	}
	var station domain.SensorStation
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		station, err = tx.Station(ctx, run.StationID)
		if err != nil {
			return err
		}
		if station.SiteID != principal.SiteID || station.Version != run.StationVersion+1 {
			return domain.ErrConflict
		}
		if passed {
			station.Status = domain.StationReady
			station.CalibrationDue = now.Add(validity)
		} else {
			station.Status = domain.StationSuspended
		}
		station.Version++
		station.UpdatedAt = now
		if err := tx.CompleteCalibration(ctx, run, station, run.StationVersion); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return domain.SensorStation{}, fmt.Errorf("complete calibration: %w", err)
	}
	event, err := audit.New(requestID, principal.UserID, principal.SiteID, "sensor_station", station.ID, "calibrate", string(run.Status), map[string]any{"run_id": run.ID}, now)
	if err != nil {
		return domain.SensorStation{}, fmt.Errorf("build calibration audit: %w", err)
	}
	event.ID = uuid.NewString()
	if err := repository.PersistAudit(ctx, s.store, event); err != nil {
		return domain.SensorStation{}, fmt.Errorf("persist calibration audit: %w", err)
	}
	return station, nil
}
