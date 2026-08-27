package postgres

import (
	"context"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (q *queries) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(q.db.QueryRow(ctx, `
SELECT id::text,email,password_hash,role,site_id::text,active,created_at
FROM users WHERE email=lower($1)`, email))
}

func (q *queries) UserByID(ctx context.Context, id string) (domain.User, error) {
	return scanUser(q.db.QueryRow(ctx, `
SELECT id::text,email,password_hash,role,site_id::text,active,created_at
FROM users WHERE id=$1`, id))
}

type rowScanner interface{ Scan(...any) error }

func scanUser(row rowScanner) (domain.User, error) {
	var user domain.User
	err := row.Scan(&user.ID, &user.Email, &user.PasswordHash, &user.Role, &user.SiteID, &user.Active, &user.CreatedAt)
	return user, mapError(err)
}

func (q *queries) InsertSession(ctx context.Context, session domain.Session) error {
	_, err := q.db.Exec(ctx, `
INSERT INTO sessions(id,user_id,token_hash,expires_at,revoked_at,created_at)
VALUES($1,$2,$3,$4,$5,$6)`, session.ID, session.UserID, session.TokenHash, session.ExpiresAt, session.RevokedAt, session.CreatedAt)
	return mapError(err)
}

func (q *queries) SessionByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error) {
	var session domain.Session
	err := q.db.QueryRow(ctx, `
SELECT id::text,user_id::text,token_hash,expires_at,revoked_at,created_at
FROM sessions WHERE token_hash=$1`, tokenHash).Scan(
		&session.ID, &session.UserID, &session.TokenHash, &session.ExpiresAt, &session.RevokedAt, &session.CreatedAt,
	)
	return session, mapError(err)
}

func (q *queries) RevokeSession(ctx context.Context, sessionID string, at time.Time) error {
	tag, err := q.db.Exec(ctx, `
UPDATE sessions SET revoked_at=$2 WHERE id=$1 AND revoked_at IS NULL`, sessionID, at)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}
