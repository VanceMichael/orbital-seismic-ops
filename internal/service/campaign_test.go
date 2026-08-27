package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func serviceContext(role domain.Role) context.Context {
	ctx := WithPrincipal(context.Background(), Principal{UserID: "actor-1", SiteID: "site-1", Role: role})
	return WithRequestID(ctx, "request-1")
}

func TestCampaignCreateIsAtomicWithAudit(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.failInsertAudit = errors.New("audit disk unavailable")
	service := NewCampaignService(store, func() time.Time { return now })
	_, err := service.Create(serviceContext(domain.RoleOperator), "CZ-12 vibration watch", now.Add(time.Hour), now.Add(3*time.Hour), "request-key")
	if err == nil {
		t.Fatal("expected audit failure")
	}
	if len(store.data.campaigns) != 0 {
		t.Fatalf("campaign leaked after audit failure: %+v", store.data.campaigns)
	}
	if len(store.data.idempotency) != 0 {
		t.Fatalf("idempotency reservation leaked: %+v", store.data.idempotency)
	}
}

func TestCampaignCreateAndIdempotentReplay(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	service := NewCampaignService(store, func() time.Time { return now })
	first, err := service.Create(serviceContext(domain.RoleEngineer), "Tower health", now.Add(time.Hour), now.Add(4*time.Hour), "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(serviceContext(domain.RoleEngineer), "Tower health", now.Add(time.Hour), now.Add(4*time.Hour), "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("idempotent replay returned different campaign: %s vs %s", first.ID, second.ID)
	}
	if len(store.data.campaigns) != 1 {
		t.Fatalf("expected one campaign, got %d", len(store.data.campaigns))
	}
	if len(store.data.audits) != 1 {
		t.Fatalf("replay should not duplicate audit, got %d", len(store.data.audits))
	}
	if _, err := service.Create(serviceContext(domain.RoleEngineer), "Different", now.Add(time.Hour), now.Add(4*time.Hour), "idem-1"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("fingerprint mismatch should conflict, got %v", err)
	}
}

func TestCampaignTransitionChecksRoleSiteVersionAndState(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.campaigns["campaign-1"] = domain.LaunchCampaign{ID: "campaign-1", SiteID: "site-1", Status: domain.CampaignDraft, Version: 1, StartsAt: now, EndsAt: now.Add(time.Hour)}
	service := NewCampaignService(store, func() time.Time { return now })
	if _, err := service.Transition(serviceContext(domain.RoleResearcher), "campaign-1", 1, domain.CampaignApproved); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("researcher transition should be forbidden, got %v", err)
	}
	if _, err := service.Transition(serviceContext(domain.RoleOperator), "campaign-1", 2, domain.CampaignApproved); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale version should conflict, got %v", err)
	}
	approved, err := service.Transition(serviceContext(domain.RoleOperator), "campaign-1", 1, domain.CampaignApproved)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != domain.CampaignApproved || approved.Version != 2 {
		t.Fatalf("unexpected approved campaign: %+v", approved)
	}
	if _, err := service.Transition(serviceContext(domain.RoleOperator), "campaign-1", 2, domain.CampaignCompleted); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("approved to completed should fail, got %v", err)
	}
}

func TestScheduleWindowRejectsOverlapAndAllowsAdjacentIntervals(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.campaigns["campaign-1"] = domain.LaunchCampaign{
		ID: "campaign-1", SiteID: "site-1", Status: domain.CampaignApproved, Version: 1,
		StartsAt: now, EndsAt: now.Add(8 * time.Hour), CreatedBy: "actor-1",
	}
	service := NewCampaignService(store, func() time.Time { return now })
	first, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-1", "PAD-A", now.Add(time.Hour), now.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != domain.WindowPlanned {
		t.Fatalf("unexpected status: %s", first.Status)
	}
	if _, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-1", "PAD-A", now.Add(90*time.Minute), now.Add(150*time.Minute)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("overlap should conflict, got %v", err)
	}
	adjacent, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-1", "PAD-A", now.Add(2*time.Hour), now.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("adjacent window should be allowed: %v", err)
	}
	if adjacent.ID == first.ID {
		t.Fatal("adjacent window should be a distinct resource")
	}
	otherPad, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-1", "PAD-B", now.Add(90*time.Minute), now.Add(150*time.Minute))
	if err != nil {
		t.Fatalf("different pad should be independent: %v", err)
	}
	if otherPad.PadCode != "PAD-B" {
		t.Fatalf("unexpected pad: %s", otherPad.PadCode)
	}
}

func TestScheduleWindowValidatesCampaignBoundariesAndTenant(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.data.campaigns["campaign-1"] = domain.LaunchCampaign{ID: "campaign-1", SiteID: "site-2", Status: domain.CampaignApproved, StartsAt: now, EndsAt: now.Add(2 * time.Hour)}
	service := NewCampaignService(store, func() time.Time { return now })
	if _, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-1", "PAD-A", now, now.Add(time.Hour)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-site campaign should look absent, got %v", err)
	}
	store.data.campaigns["campaign-1"] = domain.LaunchCampaign{ID: "campaign-1", SiteID: "site-1", Status: domain.CampaignApproved, StartsAt: now, EndsAt: now.Add(2 * time.Hour)}
	if _, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-1", "PAD-A", now.Add(time.Hour), now.Add(3*time.Hour)); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("window outside campaign should fail validation, got %v", err)
	}
}
