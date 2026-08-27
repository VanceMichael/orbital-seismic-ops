package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func monitoringFixture(now time.Time) (*fakeStore, *MonitoringService) {
	store := newFakeStore()
	store.data.campaigns["campaign-1"] = domain.LaunchCampaign{ID: "campaign-1", SiteID: "site-1", Status: domain.CampaignActive, StartsAt: now.Add(-time.Hour), EndsAt: now.Add(4 * time.Hour)}
	store.data.windows["window-1"] = domain.LaunchWindow{ID: "window-1", CampaignID: "campaign-1", PadCode: "PAD-A", Status: domain.WindowArmed, StartsAt: now.Add(-30 * time.Minute), EndsAt: now.Add(2 * time.Hour)}
	store.data.stations["station-1"] = domain.SensorStation{ID: "station-1", SiteID: "site-1", Code: "WS-01", Status: domain.StationReady, Capabilities: []string{"vibration", "timing"}, CalibrationDue: now.Add(24 * time.Hour), Version: 3}
	return store, NewMonitoringService(store, func() time.Time { return now })
}

func TestMonitoringArmRequiresWindowAndEligibleStation(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	store, service := monitoringFixture(now)
	run, err := service.Arm(serviceContext(domain.RoleOperator), "window-1", "station-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.MonitoringPending || run.WindowID != "window-1" || run.StationID != "station-1" {
		t.Fatalf("unexpected run: %+v", run)
	}
	station := store.data.stations["station-1"]
	station.CalibrationDue = now
	station.ID = "station-expired"
	store.data.stations[station.ID] = station
	if _, err := service.Arm(serviceContext(domain.RoleOperator), "window-1", station.ID); !errors.Is(err, domain.ErrExpired) {
		t.Fatalf("expired station should be rejected, got %v", err)
	}
	station.ID, station.CalibrationDue, station.Capabilities = "station-no-cap", now.Add(time.Hour), []string{"temperature"}
	store.data.stations[station.ID] = station
	if _, err := service.Arm(serviceContext(domain.RoleOperator), "window-1", station.ID); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing capability should be rejected, got %v", err)
	}
}

func TestMonitoringClaimProvidesExclusiveLeaseAndReclaimsAfterExpiry(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	clock := now
	store, _ := monitoringFixture(now)
	service := NewMonitoringService(store, func() time.Time { return clock })
	store.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", WindowID: "window-1", StationID: "station-1", Status: domain.MonitoringPending, Version: 1, CreatedAt: now}
	first, err := service.Claim(context.Background(), "worker-a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first.Owner != "worker-a" || first.LeaseUntil == nil || first.Version != 2 {
		t.Fatalf("unexpected claim: %+v", first)
	}
	if _, err := service.Claim(context.Background(), "worker-b", time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("leased run should not be claimable, got %v", err)
	}
	clock = now.Add(time.Minute)
	second, err := service.Claim(context.Background(), "worker-b", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if second.Owner != "worker-b" || second.Version != 3 {
		t.Fatalf("expired lease was not transferred: %+v", second)
	}
	if err := service.Renew(context.Background(), "run-1", "worker-a", 2, time.Minute); !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("old owner should lose lease, got %v", err)
	}
}

func TestMonitoringObservationBatchIsAtomic(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	store, service := monitoringFixture(now)
	lease := now.Add(time.Minute)
	store.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", WindowID: "window-1", StationID: "station-1", Status: domain.MonitoringClaimed, Owner: "worker-a", LeaseUntil: &lease, Version: 2, CreatedAt: now}
	store.data.failInsertObservationAt = 2
	items := []domain.Observation{
		{BatchKey: "batch-1", Sequence: 1, ObservedAt: now, PeakVelocity: 1.2, Quality: "good", Payload: []byte("one")},
		{BatchKey: "batch-1", Sequence: 2, ObservedAt: now.Add(time.Second), PeakVelocity: 1.4, Quality: "good", Payload: []byte("two")},
	}
	if err := service.Ingest(context.Background(), "run-1", "worker-a", 2, items); err == nil {
		t.Fatal("expected storage failure")
	}
	if len(store.data.observations) != 0 {
		t.Fatalf("partial observation batch leaked: %+v", store.data.observations)
	}
	if got := store.data.monitoring["run-1"]; got.Version != 2 {
		t.Fatalf("run version changed after rollback: %+v", got)
	}
}

func TestMonitoringIngestValidatesEveryObservationAndContext(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	store, service := monitoringFixture(now)
	lease := now.Add(time.Minute)
	store.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", WindowID: "window-1", StationID: "station-1", Status: domain.MonitoringClaimed, Owner: "worker-a", LeaseUntil: &lease, Version: 2}
	invalid := []domain.Observation{{BatchKey: "batch-1", Sequence: 1, ObservedAt: now.Add(3 * time.Hour), PeakVelocity: 1, Quality: "good", Payload: []byte("x")}}
	if err := service.Ingest(context.Background(), "run-1", "worker-a", 2, invalid); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("out-of-window observation should fail, got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	valid := []domain.Observation{{BatchKey: "batch-1", Sequence: 1, ObservedAt: now, PeakVelocity: 1, Quality: "good", Payload: []byte("x")}}
	if err := service.Ingest(ctx, "run-1", "worker-a", 2, valid); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context should propagate, got %v", err)
	}
}

func TestMonitoringCompletionPersistsArchiveJobInSameTransaction(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	store, service := monitoringFixture(now)
	lease := now.Add(time.Minute)
	store.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", WindowID: "window-1", StationID: "station-1", Status: domain.MonitoringRunning, Owner: "worker-a", LeaseUntil: &lease, Version: 4}
	completed, err := service.Complete(context.Background(), "run-1", "worker-a", 4)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != domain.MonitoringCompleted || completed.FinishedAt == nil {
		t.Fatalf("unexpected completion: %+v", completed)
	}
	if len(store.data.jobs) != 1 {
		t.Fatalf("expected archive job, got %+v", store.data.jobs)
	}
	for _, job := range store.data.jobs {
		if job.Kind != "archive_monitoring" || job.ObjectID != "run-1" {
			t.Fatalf("unexpected archive job: %+v", job)
		}
	}
}

func TestMonitoringFailureRetryAndPermanentOutcome(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	store, service := monitoringFixture(now)
	lease := now.Add(time.Minute)
	store.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", Status: domain.MonitoringClaimed, Owner: "worker-a", LeaseUntil: &lease, Version: 2, Attempts: 1}
	if err := service.MarkFailed(context.Background(), "run-1", "worker-a", 2, errors.New("temporary I/O"), 3); err != nil {
		t.Fatal(err)
	}
	retry := store.data.monitoring["run-1"]
	if retry.Status != domain.MonitoringPending || retry.Owner != "" || retry.LeaseUntil != nil {
		t.Fatalf("temporary failure should release run: %+v", retry)
	}
	lease2 := now.Add(time.Minute)
	retry.Status, retry.Owner, retry.LeaseUntil, retry.Version, retry.Attempts = domain.MonitoringClaimed, "worker-b", &lease2, 4, 2
	store.data.monitoring["run-1"] = retry
	if err := service.MarkFailed(context.Background(), "run-1", "worker-b", 4, domain.ErrPermanent, 3); err != nil {
		t.Fatal(err)
	}
	failed := store.data.monitoring["run-1"]
	if failed.Status != domain.MonitoringFailed || failed.FinishedAt == nil {
		t.Fatalf("permanent failure not recorded: %+v", failed)
	}
}
