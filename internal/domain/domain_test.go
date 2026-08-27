package domain

import (
	"errors"
	"testing"
	"time"
)

func TestCampaignValidate(t *testing.T) {
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		campaign LaunchCampaign
		want     error
	}{
		{name: "valid", campaign: LaunchCampaign{SiteID: "site", Name: "flight", CreatedBy: "user", StartsAt: now, EndsAt: now.Add(time.Hour)}},
		{name: "missing identity", campaign: LaunchCampaign{Name: "flight", CreatedBy: "user", StartsAt: now, EndsAt: now.Add(time.Hour)}, want: ErrValidation},
		{name: "equal times", campaign: LaunchCampaign{SiteID: "site", Name: "flight", CreatedBy: "user", StartsAt: now, EndsAt: now}, want: ErrValidation},
		{name: "reverse times", campaign: LaunchCampaign{SiteID: "site", Name: "flight", CreatedBy: "user", StartsAt: now, EndsAt: now.Add(-time.Hour)}, want: ErrValidation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.campaign.Validate()
			if tc.want == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestCampaignTransitionMatrix(t *testing.T) {
	allowed := []struct{ from, to CampaignStatus }{
		{CampaignDraft, CampaignApproved}, {CampaignDraft, CampaignCancelled},
		{CampaignApproved, CampaignActive}, {CampaignApproved, CampaignCancelled},
		{CampaignActive, CampaignCompleted}, {CampaignActive, CampaignCancelled},
	}
	for _, tc := range allowed {
		t.Run(string(tc.from)+"_to_"+string(tc.to), func(t *testing.T) {
			campaign := LaunchCampaign{Status: tc.from, Version: 9}
			if err := campaign.Transition(tc.to); err != nil {
				t.Fatal(err)
			}
			if campaign.Status != tc.to || campaign.Version != 10 {
				t.Fatalf("unexpected transition: %+v", campaign)
			}
		})
	}
	blocked := []struct{ from, to CampaignStatus }{
		{CampaignDraft, CampaignActive}, {CampaignApproved, CampaignCompleted},
		{CampaignCompleted, CampaignActive}, {CampaignCancelled, CampaignDraft},
	}
	for _, tc := range blocked {
		t.Run("blocked_"+string(tc.from)+"_to_"+string(tc.to), func(t *testing.T) {
			campaign := LaunchCampaign{Status: tc.from, Version: 3}
			if err := campaign.Transition(tc.to); !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("expected transition error, got %v", err)
			}
			if campaign.Status != tc.from || campaign.Version != 3 {
				t.Fatalf("blocked transition mutated campaign: %+v", campaign)
			}
		})
	}
}

func TestLaunchWindowValidation(t *testing.T) {
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	campaign := LaunchCampaign{ID: "campaign", Status: CampaignApproved, StartsAt: now, EndsAt: now.Add(4 * time.Hour)}
	valid := LaunchWindow{CampaignID: "campaign", PadCode: "PAD-A", StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour)}
	if err := valid.Validate(campaign); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(*LaunchWindow, *LaunchCampaign)
		want   error
	}{
		{name: "wrong campaign", mutate: func(w *LaunchWindow, _ *LaunchCampaign) { w.CampaignID = "other" }, want: ErrValidation},
		{name: "missing pad", mutate: func(w *LaunchWindow, _ *LaunchCampaign) { w.PadCode = "" }, want: ErrValidation},
		{name: "before campaign", mutate: func(w *LaunchWindow, _ *LaunchCampaign) { w.StartsAt = now.Add(-time.Second) }, want: ErrValidation},
		{name: "after campaign", mutate: func(w *LaunchWindow, _ *LaunchCampaign) { w.EndsAt = now.Add(5 * time.Hour) }, want: ErrValidation},
		{name: "draft campaign", mutate: func(_ *LaunchWindow, c *LaunchCampaign) { c.Status = CampaignDraft }, want: ErrInvalidTransition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			window, current := valid, campaign
			tc.mutate(&window, &current)
			if err := window.Validate(current); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestStationEligibility(t *testing.T) {
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	station := SensorStation{Code: "WS-01", Status: StationReady, CalibrationDue: now.Add(time.Hour), Capabilities: []string{"vibration", "timing"}}
	if err := station.Eligible(now, "vibration"); err != nil {
		t.Fatal(err)
	}
	station.Status = StationOffline
	if err := station.Eligible(now, "vibration"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("offline station error: %v", err)
	}
	station.Status, station.CalibrationDue = StationReady, now
	if err := station.Eligible(now, "vibration"); !errors.Is(err, ErrExpired) {
		t.Fatalf("due boundary error: %v", err)
	}
	station.CalibrationDue = now.Add(time.Hour)
	if err := station.Eligible(now, "pressure"); !errors.Is(err, ErrValidation) {
		t.Fatalf("capability error: %v", err)
	}
}

func TestMonitoringLeaseAndBegin(t *testing.T) {
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	until := now.Add(time.Minute)
	run := MonitoringRun{Status: MonitoringClaimed, Owner: "worker-a", LeaseUntil: &until, Version: 2}
	if !run.LeaseValid("worker-a", now) {
		t.Fatal("expected valid lease")
	}
	if run.LeaseValid("worker-b", now) {
		t.Fatal("other owner must not inherit lease")
	}
	if run.LeaseValid("worker-a", until) {
		t.Fatal("lease should expire at exact boundary")
	}
	if err := run.Begin("worker-a", now); err != nil {
		t.Fatal(err)
	}
	if run.Status != MonitoringRunning || run.Version != 3 || run.StartedAt == nil {
		t.Fatalf("unexpected begun run: %+v", run)
	}
	stale := MonitoringRun{Status: MonitoringClaimed, Owner: "worker-a", LeaseUntil: &until}
	if err := stale.Begin("worker-a", until); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("expired begin should fail, got %v", err)
	}
}

func TestObservationValidation(t *testing.T) {
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	window := LaunchWindow{StartsAt: now, EndsAt: now.Add(time.Hour)}
	valid := Observation{BatchKey: "batch", Sequence: 1, ObservedAt: now, PeakVelocity: 0, Payload: []byte("wave")}
	if err := valid.Validate(window); err != nil {
		t.Fatal(err)
	}
	valid.ObservedAt = window.EndsAt
	if err := valid.Validate(window); err != nil {
		t.Fatalf("end boundary is inclusive for captured launch samples: %v", err)
	}
	cases := []Observation{
		{Sequence: 1, ObservedAt: now, Payload: []byte("wave")},
		{BatchKey: "batch", Sequence: 0, ObservedAt: now, Payload: []byte("wave")},
		{BatchKey: "batch", Sequence: 1, ObservedAt: now},
		{BatchKey: "batch", Sequence: 1, ObservedAt: now.Add(-time.Second), Payload: []byte("wave")},
		{BatchKey: "batch", Sequence: 1, ObservedAt: now, PeakVelocity: -1, Payload: []byte("wave")},
	}
	for index, observation := range cases {
		if err := observation.Validate(window); !errors.Is(err, ErrValidation) {
			t.Fatalf("case %d expected validation error, got %v", index, err)
		}
	}
}

func TestAnomalyClosePolicy(t *testing.T) {
	cases := []struct {
		name    string
		anomaly Anomaly
		want    error
	}{
		{name: "resolved reviewed", anomaly: Anomaly{Status: AnomalyResolved, RequiredReviews: 2, CompletedReviews: 2}},
		{name: "not resolved", anomaly: Anomaly{Status: AnomalyMitigating, RequiredReviews: 1, CompletedReviews: 1}, want: ErrInvalidTransition},
		{name: "missing review", anomaly: Anomaly{Status: AnomalyResolved, RequiredReviews: 2, CompletedReviews: 1}, want: ErrConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.anomaly.CanClose()
			if tc.want == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestRoleCapabilitiesRemainDistinct(t *testing.T) {
	if !RoleOperator.CanOperate() || RoleOperator.CanCalibrate() || RoleOperator.CanAudit() {
		t.Fatal("operator capability mismatch")
	}
	if !RoleEngineer.CanOperate() || !RoleEngineer.CanCalibrate() || !RoleEngineer.CanResearch() {
		t.Fatal("engineer capability mismatch")
	}
	if RoleResearcher.CanOperate() || !RoleResearcher.CanResearch() {
		t.Fatal("researcher capability mismatch")
	}
	if !RoleAuditor.CanAudit() || RoleAuditor.CanOperate() {
		t.Fatal("auditor capability mismatch")
	}
}

func TestSessionValidityUsesRevocationAndExpiry(t *testing.T) {
	now := time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)
	session := Session{ExpiresAt: now.Add(time.Hour)}
	if !session.Valid(now) {
		t.Fatal("fresh session should be valid")
	}
	revoked := now.Add(time.Minute)
	session.RevokedAt = &revoked
	if session.Valid(now) {
		t.Fatal("revoked session should not be valid")
	}
	session.RevokedAt = nil
	if session.Valid(session.ExpiresAt) {
		t.Fatal("session expires at exact boundary")
	}
}
