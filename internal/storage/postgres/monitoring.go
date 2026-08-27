package postgres

import (
	"context"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (q *queries) InsertMonitoringRun(ctx context.Context, run domain.MonitoringRun) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO monitoring_runs(id,window_id,station_id,status,owner,lease_until,attempts,last_error,version,started_at,finished_at,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, run.ID, run.WindowID, run.StationID, run.Status,
		run.Owner, run.LeaseUntil, run.Attempts, run.LastError, run.Version, run.StartedAt, run.FinishedAt, run.CreatedAt, run.UpdatedAt)
	return mapError(err)
}

func (q *queries) MonitoringRun(ctx context.Context, id string) (domain.MonitoringRun, error) {
	return scanMonitoring(q.db.QueryRow(ctx, `
SELECT id::text,window_id::text,station_id::text,status,owner,lease_until,attempts,last_error,version,started_at,finished_at,created_at,updated_at
FROM monitoring_runs WHERE id=$1`, id))
}

func scanMonitoring(row rowScanner) (domain.MonitoringRun, error) {
	var run domain.MonitoringRun
	err := row.Scan(&run.ID, &run.WindowID, &run.StationID, &run.Status, &run.Owner, &run.LeaseUntil, &run.Attempts,
		&run.LastError, &run.Version, &run.StartedAt, &run.FinishedAt, &run.CreatedAt, &run.UpdatedAt)
	return run, mapError(err)
}

func (q *queries) ClaimMonitoringRun(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.MonitoringRun, error) {
	return scanMonitoring(q.db.QueryRow(ctx, `
WITH candidate AS (
    SELECT id FROM monitoring_runs
    WHERE (status='pending' OR (status='claimed' AND lease_until <= $2))
    ORDER BY created_at,id
    FOR UPDATE SKIP LOCKED LIMIT 1
)
UPDATE monitoring_runs r
SET status='claimed',owner=$1,lease_until=$3,attempts=r.attempts+1,version=r.version+1,updated_at=$2
FROM candidate c WHERE r.id=c.id
RETURNING r.id::text,r.window_id::text,r.station_id::text,r.status,r.owner,r.lease_until,r.attempts,r.last_error,
          r.version,r.started_at,r.finished_at,r.created_at,r.updated_at`, owner, now, leaseUntil))
}

func (q *queries) RenewMonitoringLease(ctx context.Context, id, owner string, expectedVersion int64, until time.Time) error {
	tag, err := q.db.Exec(ctx, `
UPDATE monitoring_runs SET lease_until=$4,version=version+1,updated_at=now()
WHERE id=$1 AND owner=$2 AND version=$3 AND status IN ('claimed','running') AND lease_until > now()`, id, owner, expectedVersion, until)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrLeaseLost
	}
	return nil
}

func (q *queries) UpdateMonitoringRun(ctx context.Context, run domain.MonitoringRun, expectedVersion int64) error {
	tag, err := q.db.Exec(ctx, `
UPDATE monitoring_runs SET status=$2,owner=$3,lease_until=$4,attempts=$5,last_error=$6,version=$7,
started_at=$8,finished_at=$9,updated_at=$10 WHERE id=$1 AND version=$11`, run.ID, run.Status, run.Owner,
		run.LeaseUntil, run.Attempts, run.LastError, run.Version, run.StartedAt, run.FinishedAt, run.UpdatedAt, expectedVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (q *queries) InsertObservationBatch(ctx context.Context, observations []domain.Observation) error {
	for _, observation := range observations {
		_, err := q.db.Exec(ctx, `
INSERT INTO seismic_observations(id,run_id,batch_key,sequence,observed_at,peak_velocity,quality,payload,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, observation.ID, observation.RunID, observation.BatchKey,
			observation.Sequence, observation.ObservedAt, observation.PeakVelocity, observation.Quality, observation.Payload, observation.CreatedAt)
		if err != nil {
			return mapError(err)
		}
	}
	return nil
}

func (q *queries) ObservationByID(ctx context.Context, id string) (domain.Observation, error) {
	var observation domain.Observation
	err := q.db.QueryRow(ctx, `
SELECT id::text,run_id::text,batch_key,sequence,observed_at,peak_velocity,quality,payload,created_at
FROM seismic_observations WHERE id=$1`, id).Scan(&observation.ID, &observation.RunID, &observation.BatchKey,
		&observation.Sequence, &observation.ObservedAt, &observation.PeakVelocity, &observation.Quality, &observation.Payload, &observation.CreatedAt)
	return observation, mapError(err)
}
