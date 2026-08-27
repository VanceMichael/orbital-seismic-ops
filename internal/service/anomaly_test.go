package service

import (
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func anomalyFixture(now time.Time) (*fakeStore, *AnomalyService) {
	store := newFakeStore()
	store.data.campaigns["campaign-1"] = domain.LaunchCampaign{ID: "campaign-1", SiteID: "site-1", Status: domain.CampaignActive}
	store.data.windows["window-1"] = domain.LaunchWindow{ID: "window-1", CampaignID: "campaign-1", Status: domain.WindowRunning}
	store.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", WindowID: "window-1", Status: domain.MonitoringRunning}
	store.data.observations["observation-1"] = domain.Observation{ID: "observation-1", RunID: "run-1", BatchKey: "batch-1", Sequence: 1, ObservedAt: now, Payload: []byte("wave")}
	return store, NewAnomalyService(store, func() time.Time { return now })
}

func TestOpenAnomalyBuildsCrossEntityLinkAndNotificationJob(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, service := anomalyFixture(now)
	anomaly, err := service.Open(serviceContext(domain.RoleOperator), "observation-1", domain.SeverityCritical, now.Add(15*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if anomaly.RunID != "run-1" || anomaly.ObservationID != "observation-1" {
		t.Fatalf("cross-entity links missing: %+v", anomaly)
	}
	if anomaly.Status != domain.AnomalyOpen || anomaly.RequiredReviews != 2 {
		t.Fatalf("critical anomaly policy missing: %+v", anomaly)
	}
	if len(store.data.audits) != 1 || len(store.data.jobs) != 1 {
		t.Fatalf("audit and notification should commit atomically: audits=%d jobs=%d", len(store.data.audits), len(store.data.jobs))
	}
	for _, job := range store.data.jobs {
		if job.Kind != "notify_anomaly" || job.ObjectID != anomaly.ID {
			t.Fatalf("unexpected notification job: %+v", job)
		}
	}
}

func TestOpenAnomalyRejectsPastDeadlineDuplicateAndCrossTenant(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, service := anomalyFixture(now)
	if _, err := service.Open(serviceContext(domain.RoleOperator), "observation-1", domain.SeverityLow, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("past deadline should fail, got %v", err)
	}
	first, err := service.Open(serviceContext(domain.RoleOperator), "observation-1", domain.SeverityLow, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if first.RequiredReviews != 1 {
		t.Fatalf("low anomaly should need one review: %+v", first)
	}
	if _, err := service.Open(serviceContext(domain.RoleOperator), "observation-1", domain.SeverityMedium, now.Add(time.Hour)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate observation anomaly should conflict, got %v", err)
	}
	campaign := store.data.campaigns["campaign-1"]
	campaign.SiteID = "site-2"
	store.data.campaigns[campaign.ID] = campaign
	store.data.observations["observation-2"] = domain.Observation{ID: "observation-2", RunID: "run-1", Payload: []byte("wave")}
	if _, err := service.Open(serviceContext(domain.RoleOperator), "observation-2", domain.SeverityLow, now.Add(time.Hour)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-tenant chain should look absent, got %v", err)
	}
}

func TestAnomalyClaimIsExclusiveAndChecksVersion(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, service := anomalyFixture(now)
	store.data.anomalies["anomaly-1"] = domain.Anomaly{ID: "anomaly-1", RunID: "run-1", ObservationID: "observation-1", Status: domain.AnomalyOpen, Version: 1}
	if err := service.Claim(serviceContext(domain.RoleOperator), "anomaly-1", 1); err != nil {
		t.Fatal(err)
	}
	claimed := store.data.anomalies["anomaly-1"]
	if claimed.OwnerID != "actor-1" || claimed.Status != domain.AnomalyClaimed || claimed.Version != 2 {
		t.Fatalf("unexpected claim: %+v", claimed)
	}
	if err := service.Claim(serviceContext(domain.RoleEngineer), "anomaly-1", 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second claim should conflict, got %v", err)
	}
	if err := service.Claim(serviceContext(domain.RoleResearcher), "anomaly-1", 2); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("researcher claim should be forbidden, got %v", err)
	}
}

func TestResponseActionAndAuditRollbackTogether(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, service := anomalyFixture(now)
	store.data.anomalies["anomaly-1"] = domain.Anomaly{ID: "anomaly-1", RunID: "run-1", ObservationID: "observation-1", Status: domain.AnomalyClaimed, OwnerID: "actor-1", Version: 2, RequiredReviews: 1}
	store.data.failInsertAudit = errors.New("audit unavailable")
	if _, err := service.RecordAction(serviceContext(domain.RoleOperator), "anomaly-1", "inspect tower", "mitigated", "no structural drift", 2); err == nil {
		t.Fatal("expected audit failure")
	}
	if len(store.data.actions) != 0 {
		t.Fatalf("response action leaked after rollback: %+v", store.data.actions)
	}
	if got := store.data.anomalies["anomaly-1"]; got.Status != domain.AnomalyClaimed || got.Version != 2 {
		t.Fatalf("anomaly changed after rollback: %+v", got)
	}
}

func TestResponseActionMovesClaimedAnomalyThroughMitigation(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, service := anomalyFixture(now)
	store.data.anomalies["anomaly-1"] = domain.Anomaly{ID: "anomaly-1", RunID: "run-1", ObservationID: "observation-1", Status: domain.AnomalyClaimed, OwnerID: "actor-1", Version: 2, RequiredReviews: 1}
	mitigating, err := service.RecordAction(serviceContext(domain.RoleOperator), "anomaly-1", "inspect", "needs_follow_up", "secondary scan requested", 2)
	if err != nil {
		t.Fatal(err)
	}
	if mitigating.Status != domain.AnomalyMitigating || mitigating.Version != 3 {
		t.Fatalf("unexpected intermediate state: %+v", mitigating)
	}
	resolved, err := service.RecordAction(serviceContext(domain.RoleOperator), "anomaly-1", "scan", "mitigated", "secondary scan clear", 3)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Status != domain.AnomalyResolved || resolved.Version != 4 {
		t.Fatalf("unexpected resolved state: %+v", resolved)
	}
	if len(store.data.actions) != 2 || len(store.data.audits) != 2 {
		t.Fatalf("expected two actions and audits: %d/%d", len(store.data.actions), len(store.data.audits))
	}
}

func TestHighSeverityAnomalyCannotCloseBeforeAllReviews(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, service := anomalyFixture(now)
	store.data.anomalies["anomaly-1"] = domain.Anomaly{ID: "anomaly-1", RunID: "run-1", Status: domain.AnomalyResolved, Version: 4, RequiredReviews: 2, CompletedReviews: 1}
	if _, err := service.Close(serviceContext(domain.RoleOperator), "anomaly-1", 4); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("incomplete reviews should block close, got %v", err)
	}
	anomaly := store.data.anomalies["anomaly-1"]
	anomaly.CompletedReviews = 2
	store.data.anomalies[anomaly.ID] = anomaly
	closed, err := service.Close(serviceContext(domain.RoleOperator), "anomaly-1", 4)
	if err != nil {
		t.Fatal(err)
	}
	if closed.Status != domain.AnomalyClosed || closed.Version != 5 {
		t.Fatalf("unexpected closed anomaly: %+v", closed)
	}
}

func TestCloseAnomalyEnforcesRoleAndSiteBoundary(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, anomalyService := anomalyFixture(now)
	store.data.anomalies["anomaly-1"] = domain.Anomaly{
		ID: "anomaly-1", RunID: "run-1", Status: domain.AnomalyResolved,
		Version: 3, RequiredReviews: 1, CompletedReviews: 1,
	}
	if _, err := anomalyService.Close(serviceContext(domain.RoleAuditor), "anomaly-1", 3); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("auditor close should be forbidden, got %v", err)
	}
	campaign := store.data.campaigns["campaign-1"]
	campaign.SiteID = "site-2"
	store.data.campaigns[campaign.ID] = campaign
	if _, err := anomalyService.Close(serviceContext(domain.RoleOperator), "anomaly-1", 3); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-site anomaly should look absent, got %v", err)
	}
	if persisted := store.data.anomalies["anomaly-1"]; persisted.Status != domain.AnomalyResolved || persisted.Version != 3 {
		t.Fatalf("forbidden close changed anomaly: %+v", persisted)
	}
}

func TestListAnomaliesUsesStableFilteredCursor(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, anomalyService := anomalyFixture(now)
	store.data.anomalies["a-1"] = domain.Anomaly{ID: "a-1", RunID: "run-1", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-time.Minute)}
	store.data.anomalies["a-2"] = domain.Anomaly{ID: "a-2", RunID: "run-1", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-2 * time.Minute)}
	store.data.anomalies["a-3"] = domain.Anomaly{ID: "a-3", RunID: "run-1", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-3 * time.Minute)}
	store.data.anomalies["closed"] = domain.Anomaly{ID: "closed", RunID: "run-1", Status: domain.AnomalyClosed, Severity: domain.SeverityHigh, CreatedAt: now.Add(-30 * time.Second)}
	store.data.anomalies["low"] = domain.Anomaly{ID: "low", RunID: "run-1", Status: domain.AnomalyOpen, Severity: domain.SeverityLow, CreatedAt: now.Add(-45 * time.Second)}

	first, err := anomalyService.List(serviceContext(domain.RoleResearcher), domain.AnomalyOpen, domain.SeverityHigh, "", 2)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Items) != 2 || first.Items[0].ID != "a-1" || first.Items[1].ID != "a-2" {
		t.Fatalf("first page ordering/filter = %+v", first.Items)
	}
	if first.NextCursor == "" {
		t.Fatal("first page did not return cursor")
	}

	store.data.anomalies["new-after-snapshot"] = domain.Anomaly{
		ID: "new-after-snapshot", RunID: "run-1", Status: domain.AnomalyOpen,
		Severity: domain.SeverityHigh, CreatedAt: now.Add(time.Minute),
	}
	second, err := anomalyService.List(serviceContext(domain.RoleResearcher), domain.AnomalyOpen, domain.SeverityHigh, first.NextCursor, 2)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].ID != "a-3" {
		t.Fatalf("second page should retain original snapshot: %+v", second.Items)
	}
	if second.NextCursor != "" {
		t.Fatalf("terminal page cursor = %q", second.NextCursor)
	}
}

func TestListAnomaliesRejectsInvalidFiltersLimitsAndCursors(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	_, anomalyService := anomalyFixture(now)
	ctx := serviceContext(domain.RoleAuditor)

	tests := []struct {
		name     string
		status   domain.AnomalyStatus
		severity domain.Severity
		cursor   string
		limit    int
	}{
		{name: "invalid status", status: "waiting"},
		{name: "invalid severity", severity: "extreme"},
		{name: "negative limit", limit: -1},
		{name: "oversized limit", limit: 101},
		{name: "invalid cursor", cursor: "not-base64!"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := anomalyService.List(ctx, test.status, test.severity, test.cursor, test.limit)
			if !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}
}

func TestListAnomaliesRejectsCursorFilterChange(t *testing.T) {
	now := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	store, anomalyService := anomalyFixture(now)
	store.data.anomalies["a-1"] = domain.Anomaly{ID: "a-1", RunID: "run-1", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-time.Minute)}
	store.data.anomalies["a-2"] = domain.Anomaly{ID: "a-2", RunID: "run-1", Status: domain.AnomalyOpen, Severity: domain.SeverityHigh, CreatedAt: now.Add(-2 * time.Minute)}
	first, err := anomalyService.List(serviceContext(domain.RoleOperator), domain.AnomalyOpen, domain.SeverityHigh, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.NextCursor == "" {
		t.Fatal("missing cursor")
	}
	_, err = anomalyService.List(serviceContext(domain.RoleOperator), domain.AnomalyClosed, domain.SeverityHigh, first.NextCursor, 1)
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("filter mismatch error = %v", err)
	}
}
