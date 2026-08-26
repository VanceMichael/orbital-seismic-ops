package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) Bootstrap(ctx context.Context, siteCode, siteName, timezone, email, passwordHash, role string) error {
	if siteCode == "" || siteName == "" || timezone == "" || email == "" || passwordHash == "" || role == "" {
		return fmt.Errorf("bootstrap fields are required")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return mapError(err)
	}
	defer tx.Rollback(context.Background())
	var siteID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM sites WHERE code=$1`, siteCode).Scan(&siteID)
	if err != nil {
		if err != pgx.ErrNoRows {
			return mapError(err)
		}
		siteID = uuid.NewString()
		if _, err := tx.Exec(ctx, `INSERT INTO sites(id,code,name,timezone,created_at) VALUES($1,$2,$3,$4,$5)`, siteID, siteCode, siteName, timezone, time.Now().UTC()); err != nil {
			return mapError(err)
		}
	}
	var existingRole, existingSite string
	err = tx.QueryRow(ctx, `SELECT role,site_id::text FROM users WHERE email=lower($1)`, email).Scan(&existingRole, &existingSite)
	if err == nil {
		if existingRole != role || existingSite != siteID {
			return fmt.Errorf("bootstrap user conflicts with existing identity")
		}
		return mapError(tx.Commit(ctx))
	}
	if err != pgx.ErrNoRows {
		return mapError(err)
	}
	_, err = tx.Exec(ctx, `
INSERT INTO users(id,email,password_hash,role,site_id,active,created_at)
VALUES($1,lower($2),$3,$4,$5,true,$6)`, uuid.NewString(), email, passwordHash, role, siteID, time.Now().UTC())
	if err != nil {
		return mapError(err)
	}
	return mapError(tx.Commit(ctx))
}
