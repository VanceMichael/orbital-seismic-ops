package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (q *queries) InsertAudit(ctx context.Context, event audit.Event) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO audit_events(id,request_id,actor_id,site_id,object_type,object_id,action,result,metadata,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, event.ID, event.RequestID, event.ActorID, event.SiteID, event.ObjectType,
		event.ObjectID, event.Action, event.Result, event.Metadata, event.CreatedAt)
	return mapError(err)
}

func (q *queries) ReserveIdempotency(ctx context.Context, scope, key, fingerprint string, expiresAt time.Time) (string, error) {
	var existingFingerprint, response string
	err := q.db.QueryRow(ctx, `
INSERT INTO idempotency_keys(scope,key,fingerprint,expires_at) VALUES($1,$2,$3,$4)
ON CONFLICT(scope,key) DO UPDATE SET scope=EXCLUDED.scope
RETURNING fingerprint,response`, scope, key, fingerprint, expiresAt).Scan(&existingFingerprint, &response)
	if err != nil {
		return "", mapError(err)
	}
	if existingFingerprint != fingerprint {
		return "", domain.ErrConflict
	}
	return response, nil
}

func (q *queries) CompleteIdempotency(ctx context.Context, scope, key, response string) error {
	tag, err := q.db.Exec(ctx, `
UPDATE idempotency_keys SET response=$3 WHERE scope=$1 AND key=$2 AND response=''`, scope, key, response)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (q *queries) EnqueueJob(ctx context.Context, kind, objectID string, availableAt time.Time) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO background_jobs(kind,object_id,available_at) VALUES($1,$2,$3)
ON CONFLICT(kind,object_id) DO NOTHING`, kind, objectID, availableAt)
	return mapError(err)
}

func (q *queries) ClaimJob(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.BackgroundJob, error) {
	var job domain.BackgroundJob
	err := q.db.QueryRow(ctx, `
WITH candidate AS (
    SELECT id FROM background_jobs
    WHERE available_at <= $2 AND (status='pending' OR (status='claimed' AND lease_until <= $2))
    ORDER BY available_at,id FOR UPDATE SKIP LOCKED LIMIT 1
)
UPDATE background_jobs j SET status='claimed',owner=$1,lease_until=$3,attempts=j.attempts+1,updated_at=$2
FROM candidate c WHERE j.id=c.id
RETURNING j.id,j.kind,j.object_id,j.status,j.owner,j.lease_until,j.attempts,j.last_error,j.available_at,j.created_at,j.updated_at`, owner, now, leaseUntil).Scan(
		&job.ID, &job.Kind, &job.ObjectID, &job.Status, &job.Owner, &job.LeaseUntil, &job.Attempts, &job.LastError,
		&job.AvailableAt, &job.CreatedAt, &job.UpdatedAt)
	return job, mapError(err)
}

func (q *queries) CompleteJob(ctx context.Context, id int64, owner string) error {
	tag, err := q.db.Exec(ctx, `
UPDATE background_jobs SET status='completed',owner='',lease_until=NULL,updated_at=now()
WHERE id=$1 AND owner=$2 AND status='claimed' AND lease_until > now()`, id, owner)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: completion fence rejected job %d", domain.ErrLeaseLost, id)
	}
	return nil
}

func (q *queries) FailJob(ctx context.Context, id int64, owner, message string, retryAt time.Time, permanent bool) error {
	status := domain.JobPending
	if permanent {
		status = domain.JobFailed
	}
	tag, err := q.db.Exec(ctx, `
UPDATE background_jobs SET status=$3,owner='',lease_until=NULL,last_error=$4,available_at=$5,updated_at=now()
WHERE id=$1 AND owner=$2 AND status='claimed'`, id, owner, status, message, retryAt)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrLeaseLost
	}
	return nil
}
