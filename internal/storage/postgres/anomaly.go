package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

func (q *queries) InsertAnomaly(ctx context.Context, anomaly domain.Anomaly) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO anomalies(id,run_id,observation_id,severity,status,owner_id,required_reviews,completed_reviews,deadline,version,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10,$11,$12)`, anomaly.ID, anomaly.RunID, anomaly.ObservationID,
		anomaly.Severity, anomaly.Status, anomaly.OwnerID, anomaly.RequiredReviews, anomaly.CompletedReviews, anomaly.Deadline,
		anomaly.Version, anomaly.CreatedAt, anomaly.UpdatedAt)
	return mapError(err)
}

func (q *queries) Anomaly(ctx context.Context, id string) (domain.Anomaly, error) {
	var anomaly domain.Anomaly
	err := q.db.QueryRow(ctx, `
SELECT id::text,run_id::text,observation_id::text,severity,status,COALESCE(owner_id::text,''),required_reviews,
completed_reviews,deadline,version,created_at,updated_at FROM anomalies WHERE id=$1`, id).Scan(&anomaly.ID, &anomaly.RunID,
		&anomaly.ObservationID, &anomaly.Severity, &anomaly.Status, &anomaly.OwnerID, &anomaly.RequiredReviews,
		&anomaly.CompletedReviews, &anomaly.Deadline, &anomaly.Version, &anomaly.CreatedAt, &anomaly.UpdatedAt)
	return anomaly, mapError(err)
}

func (q *queries) ListAnomalies(ctx context.Context, query repository.AnomalyListQuery) ([]domain.Anomaly, error) {
	rows, err := q.db.Query(ctx, `
SELECT a.id::text,a.run_id::text,a.observation_id::text,a.severity,a.status,COALESCE(a.owner_id::text,''),
       a.required_reviews,a.completed_reviews,a.deadline,a.version,a.created_at,a.updated_at
FROM anomalies a
JOIN monitoring_runs r ON r.id=a.run_id
JOIN launch_windows w ON w.id=r.window_id
JOIN launch_campaigns c ON c.id=w.campaign_id
WHERE c.site_id=$1
  AND ($2::text='' OR a.status=$2)
  AND ($3::text='' OR a.severity=$3)
  AND a.created_at <= $4
  AND ($5::timestamptz IS NULL OR a.created_at < $5 OR (a.created_at=$5 AND a.id::text < $6))
ORDER BY a.created_at DESC,a.id::text DESC
LIMIT $7`,
		query.SiteID, query.Status, query.Severity, query.Snapshot, query.BeforeCreatedAt, query.BeforeID, query.Limit)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	values, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Anomaly, error) {
		var anomaly domain.Anomaly
		err := row.Scan(&anomaly.ID, &anomaly.RunID, &anomaly.ObservationID, &anomaly.Severity, &anomaly.Status,
			&anomaly.OwnerID, &anomaly.RequiredReviews, &anomaly.CompletedReviews, &anomaly.Deadline,
			&anomaly.Version, &anomaly.CreatedAt, &anomaly.UpdatedAt)
		return anomaly, err
	})
	return values, mapError(err)
}

func (q *queries) ClaimAnomaly(ctx context.Context, id, owner string, expectedVersion int64) error {
	tag, err := q.db.Exec(ctx, `
UPDATE anomalies SET status='claimed',owner_id=$2,version=version+1,updated_at=now()
WHERE id=$1 AND version=$3 AND status='open' AND owner_id IS NULL`, id, owner, expectedVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (q *queries) InsertResponseAction(ctx context.Context, action domain.ResponseAction) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO response_actions(id,anomaly_id,actor_id,kind,result,notes,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7)`, action.ID, action.AnomalyID, action.ActorID, action.Kind, action.Result, action.Notes, action.CreatedAt)
	return mapError(err)
}

func (q *queries) UpdateAnomaly(ctx context.Context, anomaly domain.Anomaly, expectedVersion int64) error {
	tag, err := q.db.Exec(ctx, `
UPDATE anomalies SET severity=$2,status=$3,owner_id=NULLIF($4,''),required_reviews=$5,completed_reviews=$6,
deadline=$7,version=$8,updated_at=$9 WHERE id=$1 AND version=$10`, anomaly.ID, anomaly.Severity, anomaly.Status,
		anomaly.OwnerID, anomaly.RequiredReviews, anomaly.CompletedReviews, anomaly.Deadline, anomaly.Version, anomaly.UpdatedAt, expectedVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}
