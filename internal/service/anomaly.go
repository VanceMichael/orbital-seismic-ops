package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type AnomalyService struct {
	store repository.Store
	now   func() time.Time
}

type AnomalyPage struct {
	Items      []domain.Anomaly `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

type anomalyCursor struct {
	Version   int                  `json:"v"`
	Snapshot  time.Time            `json:"snapshot"`
	CreatedAt time.Time            `json:"created_at"`
	ID        string               `json:"id"`
	Status    domain.AnomalyStatus `json:"status,omitempty"`
	Severity  domain.Severity      `json:"severity,omitempty"`
}

func NewAnomalyService(store repository.Store, now func() time.Time) *AnomalyService {
	return &AnomalyService{store: store, now: now}
}

func (s *AnomalyService) List(ctx context.Context, status domain.AnomalyStatus, severity domain.Severity, cursor string, limit int) (AnomalyPage, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return AnomalyPage{}, err
	}
	if !validAnomalyStatus(status) {
		return AnomalyPage{}, fmt.Errorf("%w: unsupported anomaly status", domain.ErrValidation)
	}
	if !validSeverity(severity) {
		return AnomalyPage{}, fmt.Errorf("%w: unsupported anomaly severity", domain.ErrValidation)
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return AnomalyPage{}, fmt.Errorf("%w: limit must be between 1 and 100", domain.ErrValidation)
	}
	state := anomalyCursor{Version: 1, Snapshot: s.now().UTC(), Status: status, Severity: severity}
	if cursor != "" {
		state, err = decodeAnomalyCursor(cursor)
		if err != nil {
			return AnomalyPage{}, err
		}
		if state.Status != status || state.Severity != severity {
			return AnomalyPage{}, fmt.Errorf("%w: cursor filters do not match request", domain.ErrValidation)
		}
	}
	query := repository.AnomalyListQuery{
		SiteID: principal.SiteID, Status: status, Severity: severity,
		Snapshot: state.Snapshot, Limit: limit + 1,
	}
	if state.ID != "" {
		query.BeforeCreatedAt = &state.CreatedAt
		query.BeforeID = state.ID
	}
	var items []domain.Anomaly
	if err := s.store.Read(ctx, func(tx repository.Tx) error {
		var err error
		items, err = tx.ListAnomalies(ctx, query)
		return err
	}); err != nil {
		return AnomalyPage{}, fmt.Errorf("list anomalies: %w", err)
	}
	page := AnomalyPage{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[len(page.Items)-1]
		state.CreatedAt = last.CreatedAt
		state.ID = last.ID
		page.NextCursor, err = encodeAnomalyCursor(state)
		if err != nil {
			return AnomalyPage{}, fmt.Errorf("encode anomaly cursor: %w", err)
		}
	}
	return page, nil
}

func validAnomalyStatus(value domain.AnomalyStatus) bool {
	switch value {
	case "", domain.AnomalyOpen, domain.AnomalyClaimed, domain.AnomalyMitigating,
		domain.AnomalyResolved, domain.AnomalyClosed, domain.AnomalyEscalated:
		return true
	default:
		return false
	}
}

func validSeverity(value domain.Severity) bool {
	switch value {
	case "", domain.SeverityLow, domain.SeverityMedium, domain.SeverityHigh, domain.SeverityCritical:
		return true
	default:
		return false
	}
}

func encodeAnomalyCursor(cursor anomalyCursor) (string, error) {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

func decodeAnomalyCursor(value string) (anomalyCursor, error) {
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return anomalyCursor{}, fmt.Errorf("%w: invalid cursor encoding", domain.ErrValidation)
	}
	var cursor anomalyCursor
	if err := json.Unmarshal(payload, &cursor); err != nil {
		return anomalyCursor{}, fmt.Errorf("%w: invalid cursor payload", domain.ErrValidation)
	}
	if cursor.Version != 1 || cursor.Snapshot.IsZero() || cursor.CreatedAt.IsZero() || cursor.ID == "" {
		return anomalyCursor{}, fmt.Errorf("%w: incomplete cursor", domain.ErrValidation)
	}
	return cursor, nil
}

func (s *AnomalyService) Open(ctx context.Context, observationID string, severity domain.Severity, deadline time.Time) (domain.Anomaly, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.Anomaly{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.Anomaly{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.Anomaly{}, err
	}
	now := s.now().UTC()
	if !deadline.After(now) {
		return domain.Anomaly{}, fmt.Errorf("%w: deadline must be in the future", domain.ErrValidation)
	}
	reviews := 1
	if severity == domain.SeverityHigh || severity == domain.SeverityCritical {
		reviews = 2
	}
	anomaly := domain.Anomaly{ID: uuid.NewString(), ObservationID: observationID, Severity: severity, Status: domain.AnomalyOpen, RequiredReviews: reviews, Deadline: deadline.UTC(), Version: 1, CreatedAt: now, UpdatedAt: now}
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		observation, err := tx.ObservationByID(ctx, observationID)
		if err != nil {
			return err
		}
		run, err := tx.MonitoringRun(ctx, observation.RunID)
		if err != nil {
			return err
		}
		window, err := tx.Window(ctx, run.WindowID)
		if err != nil {
			return err
		}
		campaign, err := tx.Campaign(ctx, window.CampaignID)
		if err != nil {
			return err
		}
		if campaign.SiteID != principal.SiteID {
			return domain.ErrNotFound
		}
		anomaly.RunID = run.ID
		if err := tx.InsertAnomaly(ctx, anomaly); err != nil {
			return err
		}
		event, eventErr := audit.New(requestID, principal.UserID, principal.SiteID, "anomaly", anomaly.ID, "open", "success", map[string]any{"severity": severity}, now)
		if eventErr != nil {
			return eventErr
		}
		event.ID = uuid.NewString()
		if err := tx.InsertAudit(ctx, event); err != nil {
			return err
		}
		return tx.EnqueueJob(ctx, "notify_anomaly", anomaly.ID, now)
	})
	if err != nil {
		return domain.Anomaly{}, fmt.Errorf("open anomaly: %w", err)
	}
	return anomaly, nil
}

func (s *AnomalyService) Claim(ctx context.Context, anomalyID string, expectedVersion int64) error {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return err
	}
	if !principal.Role.CanOperate() {
		return domain.ErrForbidden
	}
	return s.store.WithTx(ctx, func(tx repository.Tx) error {
		anomaly, err := tx.Anomaly(ctx, anomalyID)
		if err != nil {
			return err
		}
		run, err := tx.MonitoringRun(ctx, anomaly.RunID)
		if err != nil {
			return err
		}
		window, err := tx.Window(ctx, run.WindowID)
		if err != nil {
			return err
		}
		campaign, err := tx.Campaign(ctx, window.CampaignID)
		if err != nil {
			return err
		}
		if campaign.SiteID != principal.SiteID {
			return domain.ErrNotFound
		}
		return tx.ClaimAnomaly(ctx, anomalyID, principal.UserID, expectedVersion)
	})
}

func (s *AnomalyService) RecordAction(ctx context.Context, anomalyID, kind, result, notes string, expectedVersion int64) (domain.Anomaly, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.Anomaly{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.Anomaly{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.Anomaly{}, err
	}
	now := s.now().UTC()
	var anomaly domain.Anomaly
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		anomaly, err = tx.Anomaly(ctx, anomalyID)
		if err != nil {
			return err
		}
		if anomaly.OwnerID != principal.UserID || anomaly.Version != expectedVersion {
			return domain.ErrConflict
		}
		action := domain.ResponseAction{ID: uuid.NewString(), AnomalyID: anomalyID, ActorID: principal.UserID, Kind: kind, Result: result, Notes: notes, CreatedAt: now}
		if err := tx.InsertResponseAction(ctx, action); err != nil {
			return err
		}
		if result == "mitigated" {
			anomaly.Status = domain.AnomalyResolved
		} else {
			anomaly.Status = domain.AnomalyMitigating
		}
		anomaly.Version++
		anomaly.UpdatedAt = now
		if err := tx.UpdateAnomaly(ctx, anomaly, expectedVersion); err != nil {
			return err
		}
		event, eventErr := audit.New(requestID, principal.UserID, principal.SiteID, "anomaly", anomaly.ID, "respond", result, map[string]any{"action_id": action.ID}, now)
		if eventErr != nil {
			return eventErr
		}
		event.ID = uuid.NewString()
		return tx.InsertAudit(ctx, event)
	})
	if err != nil {
		return domain.Anomaly{}, fmt.Errorf("record response action: %w", err)
	}
	return anomaly, nil
}

func (s *AnomalyService) RecordActionAsync(ctx context.Context, anomalyID, kind, result, notes string, expectedVersion int64) {
	workCtx := context.WithoutCancel(ctx)
	go func() {
		_, _ = s.RecordAction(workCtx, anomalyID, kind, result, notes, expectedVersion)
	}()
}

func (s *AnomalyService) Close(ctx context.Context, anomalyID string, expectedVersion int64) (domain.Anomaly, error) {
	principal, err := PrincipalFrom(ctx)
	if err != nil {
		return domain.Anomaly{}, err
	}
	if !principal.Role.CanOperate() {
		return domain.Anomaly{}, domain.ErrForbidden
	}
	requestID, err := RequestID(ctx)
	if err != nil {
		return domain.Anomaly{}, err
	}
	var anomaly domain.Anomaly
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		anomaly, err = tx.Anomaly(ctx, anomalyID)
		if err != nil {
			return err
		}
		if anomaly.Version != expectedVersion {
			return domain.ErrConflict
		}
		run, err := tx.MonitoringRun(ctx, anomaly.RunID)
		if err != nil {
			return err
		}
		window, err := tx.Window(ctx, run.WindowID)
		if err != nil {
			return err
		}
		campaign, err := tx.Campaign(ctx, window.CampaignID)
		if err != nil {
			return err
		}
		if campaign.SiteID != principal.SiteID {
			return domain.ErrNotFound
		}
		if err := anomaly.CanClose(); err != nil {
			return err
		}
		anomaly.Status = domain.AnomalyClosed
		anomaly.Version++
		anomaly.UpdatedAt = s.now().UTC()
		if err := tx.UpdateAnomaly(ctx, anomaly, expectedVersion); err != nil {
			return err
		}
		event, eventErr := audit.New(requestID, principal.UserID, principal.SiteID, "anomaly", anomaly.ID, "close", "success", map[string]any{"reviews": anomaly.CompletedReviews}, anomaly.UpdatedAt)
		if eventErr != nil {
			return eventErr
		}
		event.ID = uuid.NewString()
		return tx.InsertAudit(ctx, event)
	})
	if err != nil {
		return domain.Anomaly{}, fmt.Errorf("close anomaly: %w", err)
	}
	return anomaly, nil
}
