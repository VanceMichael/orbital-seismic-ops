package service

import (
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func TestCalibrationAuditFailureRollsBackOutcome(t *testing.T) {
	now := time.Date(2026, 8, 27, 9, 30, 0, 0, time.UTC)

	t.Run("audit failure preserves the running calibration", func(t *testing.T) {
		store := newFakeStore()
		store.data.stations["station-rollback"] = domain.SensorStation{
			ID: "station-rollback", SiteID: "site-1", Code: "RB-01",
			Status: domain.StationOffline, Version: 12,
		}
		service := NewCalibrationService(store, func() time.Time { return now })
		run, err := service.Begin(serviceContext(domain.RoleEngineer), "station-rollback")
		if err != nil {
			t.Fatal(err)
		}
		beforeStation := store.data.stations[run.StationID]
		beforeRun := store.data.calibrations[run.ID]
		store.data.failInsertAudit = errors.New("audit storage unavailable")

		if _, err := service.Complete(serviceContext(domain.RoleEngineer), run, true, "timing and gain accepted", 14*24*time.Hour); err == nil {
			t.Fatal("expected audit persistence failure")
		}
		if got := store.data.stations[run.StationID]; got.Status != domain.StationCalibrating || got.Version != beforeStation.Version {
			t.Fatalf("station changed despite audit failure: before=%+v after=%+v", beforeStation, got)
		}
		if got := store.data.calibrations[run.ID]; got.Status != domain.CalibrationRunning || got.Report != beforeRun.Report || got.FinishedAt != beforeRun.FinishedAt {
			t.Fatalf("calibration changed despite audit failure: before=%+v after=%+v", beforeRun, got)
		}
		if len(store.data.audits) != 0 {
			t.Fatalf("audit failure left records behind: %+v", store.data.audits)
		}
	})

	t.Run("successful passed calibration commits station run and audit", func(t *testing.T) {
		store := newFakeStore()
		store.data.stations["station-pass"] = domain.SensorStation{
			ID: "station-pass", SiteID: "site-1", Code: "PASS-01",
			Status: domain.StationOffline, Version: 3,
		}
		service := NewCalibrationService(store, func() time.Time { return now })
		run, err := service.Begin(serviceContext(domain.RoleEngineer), "station-pass")
		if err != nil {
			t.Fatal(err)
		}
		station, err := service.Complete(serviceContext(domain.RoleEngineer), run, true, "calibration accepted", 30*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if station.Status != domain.StationReady || store.data.calibrations[run.ID].Status != domain.CalibrationPassed {
			t.Fatalf("passed completion did not commit: station=%+v run=%+v", station, store.data.calibrations[run.ID])
		}
		if len(store.data.audits) != 1 || store.data.audits[0].Result != string(domain.CalibrationPassed) {
			t.Fatalf("passed completion audit mismatch: %+v", store.data.audits)
		}
	})

	t.Run("successful failed calibration suspends atomically with audit", func(t *testing.T) {
		store := newFakeStore()
		store.data.stations["station-fail"] = domain.SensorStation{
			ID: "station-fail", SiteID: "site-1", Code: "FAIL-01",
			Status: domain.StationReady, Version: 5,
		}
		service := NewCalibrationService(store, func() time.Time { return now })
		run, err := service.Begin(serviceContext(domain.RoleEngineer), "station-fail")
		if err != nil {
			t.Fatal(err)
		}
		station, err := service.Complete(serviceContext(domain.RoleEngineer), run, false, "clock drift outside tolerance", 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if station.Status != domain.StationSuspended || store.data.calibrations[run.ID].Status != domain.CalibrationFailed {
			t.Fatalf("failed completion did not commit: station=%+v run=%+v", station, store.data.calibrations[run.ID])
		}
		if len(store.data.audits) != 1 || store.data.audits[0].Result != string(domain.CalibrationFailed) {
			t.Fatalf("failed completion audit mismatch: %+v", store.data.audits)
		}
	})
}
