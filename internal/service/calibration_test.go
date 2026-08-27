package service

import (
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func TestCalibrationPassMakesStationReadyWithNewValidity(t *testing.T) {
	now := time.Date(2026, 8, 26, 11, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.stations["station-1"] = domain.SensorStation{ID: "station-1", SiteID: "site-1", Code: "WS-01", Status: domain.StationOffline, Version: 7, Capabilities: []string{"vibration"}}
	service := NewCalibrationService(store, func() time.Time { return now })
	run, err := service.Begin(serviceContext(domain.RoleEngineer), "station-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.StationVersion != 7 || run.Status != domain.CalibrationRunning {
		t.Fatalf("unexpected run: %+v", run)
	}
	if got := store.data.stations["station-1"]; got.Status != domain.StationCalibrating || got.Version != 8 {
		t.Fatalf("station not reserved for calibration: %+v", got)
	}
	station, err := service.Complete(serviceContext(domain.RoleEngineer), run, true, "gain and timing within tolerance", 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if station.Status != domain.StationReady {
		t.Fatalf("expected ready station, got %s", station.Status)
	}
	if !station.CalibrationDue.Equal(now.Add(30 * 24 * time.Hour)) {
		t.Fatalf("unexpected due date: %s", station.CalibrationDue)
	}
	if station.Version != 9 {
		t.Fatalf("expected two lifecycle version changes, got %d", station.Version)
	}
}

func TestCalibrationFailureSuspendsStation(t *testing.T) {
	now := time.Date(2026, 8, 26, 11, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.stations["station-1"] = domain.SensorStation{ID: "station-1", SiteID: "site-1", Status: domain.StationReady, Version: 1, CalibrationDue: now.Add(time.Hour)}
	service := NewCalibrationService(store, func() time.Time { return now })
	run, err := service.Begin(serviceContext(domain.RoleEngineer), "station-1")
	if err != nil {
		t.Fatal(err)
	}
	station, err := service.Complete(serviceContext(domain.RoleEngineer), run, false, "clock drift exceeds tolerance", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if station.Status != domain.StationSuspended {
		t.Fatalf("failed calibration should suspend station: %+v", station)
	}
	if got := store.data.calibrations[run.ID]; got.Status != domain.CalibrationFailed || got.Report == "" || got.FinishedAt == nil {
		t.Fatalf("failure report not persisted: %+v", got)
	}
}

func TestCalibrationRejectsWrongRoleAndStaleStationVersion(t *testing.T) {
	now := time.Date(2026, 8, 26, 11, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.stations["station-1"] = domain.SensorStation{ID: "station-1", SiteID: "site-1", Status: domain.StationOffline, Version: 1}
	service := NewCalibrationService(store, func() time.Time { return now })
	if _, err := service.Begin(serviceContext(domain.RoleOperator), "station-1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator should not calibrate, got %v", err)
	}
	run, err := service.Begin(serviceContext(domain.RoleEngineer), "station-1")
	if err != nil {
		t.Fatal(err)
	}
	station := store.data.stations["station-1"]
	station.Version++
	store.data.stations[station.ID] = station
	if _, err := service.Complete(serviceContext(domain.RoleEngineer), run, true, "pass", time.Hour); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale calibration should conflict, got %v", err)
	}
}

func TestCalibrationCompletionRequiresReportAndPositiveValidity(t *testing.T) {
	now := time.Date(2026, 8, 26, 11, 0, 0, 0, time.UTC)
	store := newFakeStore()
	service := NewCalibrationService(store, func() time.Time { return now })
	run := domain.CalibrationRun{ID: "run-1", StationID: "station-1", StationVersion: 1}
	if _, err := service.Complete(serviceContext(domain.RoleEngineer), run, true, "", time.Hour); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("empty report should fail, got %v", err)
	}
	if _, err := service.Complete(serviceContext(domain.RoleEngineer), run, true, "pass", 0); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("zero validity should fail, got %v", err)
	}
}
