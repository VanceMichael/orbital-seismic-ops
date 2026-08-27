package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type windowRaceStore struct {
	*fakeStore
	arrived chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *windowRaceStore) Read(ctx context.Context, fn func(repository.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	snapshot := s.data.clone()
	s.mu.Unlock()
	return fn(&windowRaceTx{Tx: snapshot, store: s})
}

type windowRaceTx struct {
	repository.Tx
	store *windowRaceStore
}

func (tx *windowRaceTx) OverlappingWindows(ctx context.Context, siteID, pad string, start, end time.Time) ([]domain.LaunchWindow, error) {
	windows, err := tx.Tx.OverlappingWindows(ctx, siteID, pad, start, end)
	tx.store.arrived <- struct{}{}
	<-tx.store.release
	return windows, err
}

func TestConcurrentWindowSchedulingKeepsSingleReservation(t *testing.T) {
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	base := newFakeStore()
	base.data.campaigns["campaign-race"] = domain.LaunchCampaign{ID: "campaign-race", SiteID: "site-1", Status: domain.CampaignApproved, StartsAt: now, EndsAt: now.Add(4 * time.Hour), Version: 1}
	store := &windowRaceStore{fakeStore: base, arrived: make(chan struct{}, 2), release: make(chan struct{})}
	service := NewCampaignService(store, func() time.Time { return now })
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := service.ScheduleWindow(serviceContext(domain.RoleOperator), "campaign-race", "PAD-RACE", now.Add(time.Hour), now.Add(2*time.Hour))
			errs <- err
		}()
	}
	<-store.arrived
	<-store.arrived
	close(store.release)
	var succeeded int
	for range 2 {
		if <-errs == nil {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatalf("concurrent overlapping schedules succeeded=%d, want 1", succeeded)
	}
	if len(store.data.windows) != 1 {
		t.Fatalf("persisted overlapping windows: %+v", store.data.windows)
	}
}
