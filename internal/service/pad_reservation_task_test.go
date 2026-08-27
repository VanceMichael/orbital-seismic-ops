package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	postgresstore "github.com/VanceMichael/orbital-seismic-ops/internal/storage/postgres"
)

type padReservationGate struct {
	repository.Store
	arrivals atomic.Int32
	ready    chan struct{}
	once     sync.Once
}

type padReservationGateTx struct {
	repository.Tx
	gate *padReservationGate
}

func newPadReservationGate(store repository.Store) *padReservationGate {
	return &padReservationGate{Store: store, ready: make(chan struct{})}
}

func (s *padReservationGate) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	return s.Store.WithTx(ctx, func(tx repository.Tx) error {
		return fn(&padReservationGateTx{Tx: tx, gate: s})
	})
}

func (s *padReservationGate) Read(ctx context.Context, fn func(repository.Tx) error) error {
	return s.Store.Read(ctx, func(tx repository.Tx) error {
		return fn(&padReservationGateTx{Tx: tx, gate: s})
	})
}

func (tx *padReservationGateTx) OverlappingWindows(ctx context.Context, siteID, padCode string, startsAt, endsAt time.Time) ([]domain.LaunchWindow, error) {
	if tx.gate.arrivals.Add(1) <= 2 {
		if tx.gate.arrivals.Load() == 2 {
			tx.gate.once.Do(func() { close(tx.gate.ready) })
		}
		select {
		case <-tx.gate.ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return tx.Tx.OverlappingWindows(ctx, siteID, padCode, startsAt, endsAt)
}

func TestParallelPadReservationsPreserveSingleOwner(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	store, err := postgresstore.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate PostgreSQL store: %v", err)
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open PostgreSQL assertion pool: %v", err)
	}
	t.Cleanup(pool.Close)

	now := time.Date(2026, 8, 27, 2, 0, 0, 0, time.UTC)
	siteID := uuid.NewString()
	actorID := uuid.NewString()
	campaignIDs := []string{uuid.NewString(), uuid.NewString()}
	if _, err := pool.Exec(ctx, `
INSERT INTO sites(id,code,name,timezone,created_at)
VALUES($1,$2,'Pad ownership site','Asia/Shanghai',$3)`, siteID, "PAD-OWNER-"+uuid.NewString(), now); err != nil {
		t.Fatalf("seed site: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM sites WHERE id=$1", siteID)
	})
	if _, err := pool.Exec(ctx, `
INSERT INTO users(id,email,password_hash,role,site_id,active,created_at)
VALUES($1,$2,'hash','operator',$3,true,$4)`, actorID, uuid.NewString()+"@example.test", siteID, now); err != nil {
		t.Fatalf("seed operator: %v", err)
	}
	for index, campaignID := range campaignIDs {
		if _, err := pool.Exec(ctx, `
INSERT INTO launch_campaigns(id,site_id,name,status,starts_at,ends_at,version,created_by,created_at,updated_at)
VALUES($1,$2,$3,'approved',$4,$5,1,$6,$4,$4)`, campaignID, siteID,
			fmt.Sprintf("Pad ownership campaign %d", index+1), now, now.Add(8*time.Hour), actorID); err != nil {
			t.Fatalf("seed campaign %d: %v", index+1, err)
		}
	}

	service := NewCampaignService(newPadReservationGate(store), func() time.Time { return now })
	requestContext := func(suffix string) context.Context {
		requestCtx := WithPrincipal(context.Background(), Principal{UserID: actorID, SiteID: siteID, Role: domain.RoleOperator})
		return WithRequestID(requestCtx, "pad-reservation-"+suffix)
	}
	start := make(chan struct{})
	outcomes := make(chan error, len(campaignIDs))
	for index, campaignID := range campaignIDs {
		go func(index int, campaignID string) {
			<-start
			_, scheduleErr := service.ScheduleWindow(requestContext(fmt.Sprintf("parallel-%d", index)), campaignID,
				"PAD-X", now.Add(time.Hour), now.Add(3*time.Hour))
			outcomes <- scheduleErr
		}(index, campaignID)
	}
	close(start)

	successes := 0
	conflicts := 0
	for range campaignIDs {
		switch scheduleErr := <-outcomes; {
		case scheduleErr == nil:
			successes++
		case errors.Is(scheduleErr, domain.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected parallel reservation result: %v", scheduleErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("parallel reservation outcomes: successes=%d conflicts=%d, want 1/1", successes, conflicts)
	}

	var overlappingWindows int
	if err := pool.QueryRow(ctx, `
SELECT count(*) FROM launch_windows
WHERE campaign_id = ANY($1::uuid[]) AND pad_code='PAD-X' AND starts_at < $3 AND ends_at > $2`,
		campaignIDs, now.Add(time.Hour), now.Add(3*time.Hour)).Scan(&overlappingWindows); err != nil {
		t.Fatalf("count overlapping windows: %v", err)
	}
	if overlappingWindows != 1 {
		t.Fatalf("persisted overlapping reservations=%d, want one owner", overlappingWindows)
	}
	var scheduleAudits int
	if err := pool.QueryRow(ctx, `
SELECT count(*) FROM audit_events
WHERE site_id=$1 AND object_type='launch_window' AND action='schedule'`, siteID).Scan(&scheduleAudits); err != nil {
		t.Fatalf("count scheduling audits: %v", err)
	}
	if scheduleAudits != 1 {
		t.Fatalf("scheduling audits=%d, want one committed reservation", scheduleAudits)
	}

	if _, err := service.ScheduleWindow(requestContext("adjacent"), campaignIDs[0], "PAD-X", now.Add(3*time.Hour), now.Add(4*time.Hour)); err != nil {
		t.Fatalf("adjacent window should remain schedulable: %v", err)
	}
	if _, err := service.ScheduleWindow(requestContext("other-pad"), campaignIDs[1], "PAD-Y", now.Add(2*time.Hour), now.Add(4*time.Hour)); err != nil {
		t.Fatalf("another pad should remain independently schedulable: %v", err)
	}
	var allWindows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM launch_windows WHERE campaign_id = ANY($1::uuid[])", campaignIDs).Scan(&allWindows); err != nil {
		t.Fatalf("count final windows: %v", err)
	}
	if allWindows != 3 {
		t.Fatalf("final windows=%d, want one contested and two legal reservations", allWindows)
	}
}
