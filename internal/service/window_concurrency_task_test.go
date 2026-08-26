package service

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	postgresstore "github.com/VanceMichael/orbital-seismic-ops/internal/storage/postgres"
)

type schedulingBarrierStore struct {
	repository.Store

	mu       sync.Mutex
	readers  int
	released chan struct{}
	once     sync.Once
}

type schedulingBarrierTx struct {
	repository.Tx
	store *schedulingBarrierStore
}

func newSchedulingBarrierStore(store repository.Store) *schedulingBarrierStore {
	return &schedulingBarrierStore{Store: store, released: make(chan struct{})}
}

func (s *schedulingBarrierStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	return s.Store.WithTx(ctx, func(tx repository.Tx) error {
		return fn(&schedulingBarrierTx{Tx: tx, store: s})
	})
}

func (s *schedulingBarrierStore) Read(ctx context.Context, fn func(repository.Tx) error) error {
	return s.Store.Read(ctx, func(tx repository.Tx) error {
		return fn(&schedulingBarrierTx{Tx: tx, store: s})
	})
}

func (tx *schedulingBarrierTx) OverlappingWindows(ctx context.Context, siteID, padCode string, start, end time.Time) ([]domain.LaunchWindow, error) {
	tx.store.mu.Lock()
	if tx.store.readers < 2 {
		tx.store.readers++
		if tx.store.readers == 2 {
			tx.store.once.Do(func() { close(tx.store.released) })
		}
		tx.store.mu.Unlock()
		select {
		case <-tx.store.released:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else {
		tx.store.mu.Unlock()
	}
	return tx.Tx.OverlappingWindows(ctx, siteID, padCode, start, end)
}

func TestConcurrentLaunchWindowRequestsKeepPadExclusive(t *testing.T) {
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
		t.Fatalf("open PostgreSQL seed connection: %v", err)
	}
	t.Cleanup(pool.Close)

	now := time.Date(2026, 8, 26, 16, 0, 0, 0, time.UTC)
	siteID, actorID := uuid.NewString(), uuid.NewString()
	campaignA, campaignB := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
INSERT INTO sites(id,code,name,timezone,created_at)
VALUES($1,$2,'Concurrency launch site','Asia/Shanghai',$3)`, siteID, "LOCK-"+uuid.NewString(), now); err != nil {
		t.Fatalf("seed site: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM sites WHERE id=$1", siteID) })
	if _, err := pool.Exec(ctx, `
INSERT INTO users(id,email,password_hash,role,site_id,active,created_at)
VALUES($1,$2,'hash','operator',$3,true,$4)`, actorID, uuid.NewString()+"@example.test", siteID, now); err != nil {
		t.Fatalf("seed operator: %v", err)
	}
	for _, campaignID := range []string{campaignA, campaignB} {
		if _, err := pool.Exec(ctx, `
INSERT INTO launch_campaigns(id,site_id,name,status,starts_at,ends_at,version,created_by,created_at,updated_at)
VALUES($1,$2,$3,'approved',$4,$5,1,$6,$4,$4)`,
			campaignID, siteID, "Concurrent pad campaign "+campaignID, now, now.Add(8*time.Hour), actorID); err != nil {
			t.Fatalf("seed campaign: %v", err)
		}
	}

	barrierStore := newSchedulingBarrierStore(store)
	campaigns := NewCampaignService(barrierStore, func() time.Time { return now })
	requestContext := func(requestID string) context.Context {
		requestCtx := WithPrincipal(context.Background(), Principal{UserID: actorID, SiteID: siteID, Role: domain.RoleOperator})
		return WithRequestID(requestCtx, requestID)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for index, campaignID := range []string{campaignA, campaignB} {
		workers.Add(1)
		go func(index int, id string) {
			defer workers.Done()
			<-start
			_, err := campaigns.ScheduleWindow(requestContext("concurrent-window-"+string(rune('a'+index))), id, "PAD-C", now.Add(time.Hour), now.Add(3*time.Hour))
			results <- err
		}(index, campaignID)
	}
	close(start)
	workers.Wait()
	close(results)

	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, domain.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected scheduling result: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("overlapping pad reservations: successes=%d conflicts=%d, want 1/1", successes, conflicts)
	}
	var overlapping int
	if err := pool.QueryRow(ctx, `
SELECT count(*) FROM launch_windows
WHERE pad_code='PAD-C' AND starts_at < $2 AND ends_at > $1`, now.Add(time.Hour), now.Add(3*time.Hour)).Scan(&overlapping); err != nil {
		t.Fatalf("read persisted launch windows: %v", err)
	}
	if overlapping != 1 {
		t.Fatalf("persisted overlapping windows=%d, want exactly one", overlapping)
	}
	if _, err := campaigns.ScheduleWindow(requestContext("adjacent-window"), campaignA, "PAD-C", now.Add(3*time.Hour), now.Add(4*time.Hour)); err != nil {
		t.Fatalf("adjacent reservation should remain available: %v", err)
	}
	if _, err := campaigns.ScheduleWindow(requestContext("independent-pad"), campaignB, "PAD-D", now.Add(2*time.Hour), now.Add(4*time.Hour)); err != nil {
		t.Fatalf("different pad should remain independent: %v", err)
	}
	var persisted int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM launch_windows WHERE campaign_id IN ($1,$2)", campaignA, campaignB).Scan(&persisted); err != nil {
		t.Fatalf("count persisted launch windows: %v", err)
	}
	if persisted != 3 {
		t.Fatalf("persisted windows=%d, want winner plus two legal reservations", persisted)
	}
}
