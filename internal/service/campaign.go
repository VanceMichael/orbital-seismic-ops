package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type CampaignService struct {
	store repository.Store
	now   func() time.Time
}

func NewCampaignService(store repository.Store, now func() time.Time) *CampaignService {
	return &CampaignService{store: store, now: now}
}

func (s *CampaignService) Create(ctx context.Context, name string, startsAt, endsAt time.Time, idempotencyKey string) (domain.LaunchCampaign, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.LaunchCampaign{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.LaunchCampaign{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.LaunchCampaign{}, err
	}
	now := s.now().UTC()
	campaign := domain.LaunchCampaign{
		ID: uuid.NewString(), SiteID: principal.SiteID, Name: name, Status: domain.CampaignDraft,
		StartsAt: startsAt.UTC(), EndsAt: endsAt.UTC(), Version: 1, CreatedBy: principal.UserID,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := campaign.Validate(); err != nil {
		return domain.LaunchCampaign{}, err
	}
	fingerprint := fmt.Sprintf("%s|%s|%s", name, campaign.StartsAt, campaign.EndsAt)
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		if idempotencyKey != "" {
			prior, err := tx.ReserveIdempotency(ctx, "campaign:create:"+principal.SiteID, idempotencyKey, fingerprint, now.Add(24*time.Hour))
			if err != nil {
				return err
			}
			if prior != "" {
				var restored domain.LaunchCampaign
				if json.Unmarshal([]byte(prior), &restored) != nil {
					return fmt.Errorf("%w: corrupt idempotency response", domain.ErrDependency)
				}
				campaign = restored
				return nil
			}
		}
		if err := tx.InsertCampaign(ctx, campaign); err != nil {
			return err
		}
		event, err := audit.New(requestID, principal.UserID, principal.SiteID, "launch_campaign", campaign.ID, "create", "success", map[string]any{"name": campaign.Name}, now)
		if err != nil {
			return err
		}
		event.ID = uuid.NewString()
		if err := tx.InsertAudit(ctx, event); err != nil {
			return err
		}
		if idempotencyKey != "" {
			encoded, _ := json.Marshal(campaign)
			return tx.CompleteIdempotency(ctx, "campaign:create:"+principal.SiteID, idempotencyKey, string(encoded))
		}
		return nil
	})
	if err != nil {
		return domain.LaunchCampaign{}, fmt.Errorf("create campaign: %w", err)
	}
	return campaign, nil
}

func (s *CampaignService) Transition(ctx context.Context, campaignID string, expectedVersion int64, next domain.CampaignStatus) (domain.LaunchCampaign, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.LaunchCampaign{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.LaunchCampaign{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.LaunchCampaign{}, err
	}
	var campaign domain.LaunchCampaign
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		campaign, err = tx.Campaign(ctx, campaignID)
		if err != nil {
			return err
		}
		if campaign.SiteID != principal.SiteID {
			return domain.ErrNotFound
		}
		if campaign.Version != expectedVersion {
			return domain.ErrConflict
		}
		if err := campaign.Transition(next); err != nil {
			return err
		}
		campaign.UpdatedAt = s.now().UTC()
		if err := tx.UpdateCampaign(ctx, campaign, expectedVersion); err != nil {
			return err
		}
		event, eventErr := audit.New(requestID, principal.UserID, principal.SiteID, "launch_campaign", campaign.ID, "transition", "success", map[string]any{"status": next}, campaign.UpdatedAt)
		if eventErr != nil {
			return eventErr
		}
		event.ID = uuid.NewString()
		return tx.InsertAudit(ctx, event)
	})
	if err != nil {
		return domain.LaunchCampaign{}, fmt.Errorf("transition campaign: %w", err)
	}
	return campaign, nil
}

func (s *CampaignService) ScheduleWindow(ctx context.Context, campaignID, padCode string, startsAt, endsAt time.Time) (domain.LaunchWindow, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.LaunchWindow{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.LaunchWindow{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.LaunchWindow{}, err
	}
	now := s.now().UTC()
	window := domain.LaunchWindow{ID: uuid.NewString(), CampaignID: campaignID, PadCode: padCode, StartsAt: startsAt.UTC(), EndsAt: endsAt.UTC(), Status: domain.WindowPlanned, Version: 1, CreatedAt: now, UpdatedAt: now}
	// Availability is checked first so the write transaction only holds a
	// connection while persisting the accepted schedule.
	err = s.store.Read(ctx, func(tx repository.Tx) error {
		campaign, err := tx.Campaign(ctx, campaignID)
		if err != nil {
			return err
		}
		if campaign.SiteID != principal.SiteID {
			return domain.ErrNotFound
		}
		if err := window.Validate(campaign); err != nil {
			return err
		}
		overlaps, err := tx.OverlappingWindows(ctx, principal.SiteID, padCode, window.StartsAt, window.EndsAt)
		if err != nil {
			return err
		}
		if len(overlaps) > 0 {
			return fmt.Errorf("%w: launch pad already reserved", domain.ErrConflict)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.LaunchWindow{}, err
		}
		return domain.LaunchWindow{}, fmt.Errorf("schedule launch window: %w", err)
	}
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		if err := tx.InsertWindow(ctx, window); err != nil {
			return err
		}
		event, eventErr := audit.New(requestID, principal.UserID, principal.SiteID, "launch_window", window.ID, "schedule", "success", map[string]any{"campaign_id": campaignID, "pad_code": padCode}, now)
		if eventErr != nil {
			return eventErr
		}
		event.ID = uuid.NewString()
		return tx.InsertAudit(ctx, event)
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.LaunchWindow{}, err
		}
		return domain.LaunchWindow{}, fmt.Errorf("schedule launch window: %w", err)
	}
	return window, nil
}
