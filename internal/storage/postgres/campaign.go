package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (q *queries) InsertCampaign(ctx context.Context, campaign domain.LaunchCampaign) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO launch_campaigns(id,site_id,name,status,starts_at,ends_at,version,created_by,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, campaign.ID, campaign.SiteID, campaign.Name, campaign.Status,
		campaign.StartsAt, campaign.EndsAt, campaign.Version, campaign.CreatedBy, campaign.CreatedAt, campaign.UpdatedAt)
	return mapError(err)
}

func (q *queries) Campaign(ctx context.Context, id string) (domain.LaunchCampaign, error) {
	var campaign domain.LaunchCampaign
	err := q.db.QueryRow(ctx, `
SELECT id::text,site_id::text,name,status,starts_at,ends_at,version,created_by::text,created_at,updated_at
FROM launch_campaigns WHERE id=$1`, id).Scan(&campaign.ID, &campaign.SiteID, &campaign.Name, &campaign.Status,
		&campaign.StartsAt, &campaign.EndsAt, &campaign.Version, &campaign.CreatedBy, &campaign.CreatedAt, &campaign.UpdatedAt)
	return campaign, mapError(err)
}

func (q *queries) UpdateCampaign(ctx context.Context, campaign domain.LaunchCampaign, expectedVersion int64) error {
	tag, err := q.db.Exec(ctx, `
UPDATE launch_campaigns SET status=$2,version=$3,updated_at=$4
WHERE id=$1 AND version=$5`, campaign.ID, campaign.Status, campaign.Version, campaign.UpdatedAt, expectedVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (q *queries) InsertWindow(ctx context.Context, window domain.LaunchWindow) error {
	// A transaction-scoped advisory lock serializes conflicting checks for a pad,
	// while the overlap query remains visible to callers for a useful conflict.
	if _, err := q.db.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, window.PadCode); err != nil {
		return mapError(err)
	}
	_, err := q.db.Exec(ctx, `
INSERT INTO launch_windows(id,campaign_id,pad_code,starts_at,ends_at,status,version,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, window.ID, window.CampaignID, window.PadCode, window.StartsAt,
		window.EndsAt, window.Status, window.Version, window.CreatedAt, window.UpdatedAt)
	return mapError(err)
}

func (q *queries) Window(ctx context.Context, id string) (domain.LaunchWindow, error) {
	var window domain.LaunchWindow
	err := q.db.QueryRow(ctx, `
SELECT id::text,campaign_id::text,pad_code,starts_at,ends_at,status,version,created_at,updated_at
FROM launch_windows WHERE id=$1`, id).Scan(&window.ID, &window.CampaignID, &window.PadCode, &window.StartsAt,
		&window.EndsAt, &window.Status, &window.Version, &window.CreatedAt, &window.UpdatedAt)
	return window, mapError(err)
}

func (q *queries) OverlappingWindows(ctx context.Context, siteID, padCode string, start, end time.Time) ([]domain.LaunchWindow, error) {
	if _, err := q.db.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, padCode); err != nil {
		return nil, mapError(err)
	}
	rows, err := q.db.Query(ctx, `
SELECT w.id::text,w.campaign_id::text,w.pad_code,w.starts_at,w.ends_at,w.status,w.version,w.created_at,w.updated_at
FROM launch_windows w JOIN launch_campaigns c ON c.id=w.campaign_id
WHERE c.site_id=$1 AND w.pad_code=$2 AND w.status NOT IN ('closed','cancelled')
  AND tstzrange(w.starts_at,w.ends_at,'[)') && tstzrange($3,$4,'[)')
ORDER BY w.starts_at`, siteID, padCode, start, end)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	windows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.LaunchWindow, error) {
		var value domain.LaunchWindow
		err := row.Scan(&value.ID, &value.CampaignID, &value.PadCode, &value.StartsAt, &value.EndsAt,
			&value.Status, &value.Version, &value.CreatedAt, &value.UpdatedAt)
		return value, err
	})
	return windows, mapError(err)
}
