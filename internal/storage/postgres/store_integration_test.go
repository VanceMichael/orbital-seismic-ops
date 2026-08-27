package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

func integrationDatabaseURL(t *testing.T) string {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is required for PostgreSQL integration tests")
	}
	return databaseURL
}

func openIntegrationStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), integrationDatabaseURL(t))
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate integration database: %v", err)
	}
	if _, err := store.pool.Exec(context.Background(), `
TRUNCATE TABLE
    anomaly_reviews,
    response_actions,
    anomalies,
    seismic_observations,
    monitoring_runs,
    calibration_runs,
    sensor_stations,
    launch_windows,
    launch_campaigns,
    sessions,
    audit_events,
    idempotency_keys,
    background_jobs,
    users,
    sites
RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("reset integration database: %v", err)
	}
	return store
}

func bootstrapIdentity(t *testing.T, store *Store) (string, string) {
	t.Helper()
	ctx := context.Background()
	if err := store.Bootstrap(ctx, "WENCHANG", "Wenchang Commercial Launch Site", "Asia/Shanghai", "engineer@example.test", "bcrypt-hash", "engineer"); err != nil {
		t.Fatalf("bootstrap identity: %v", err)
	}
	var siteID, userID string
	if err := store.pool.QueryRow(ctx, `
SELECT s.id::text,u.id::text
FROM sites s JOIN users u ON u.site_id=s.id
WHERE s.code='WENCHANG' AND u.email='engineer@example.test'`).Scan(&siteID, &userID); err != nil {
		t.Fatalf("read bootstrap identity: %v", err)
	}
	return siteID, userID
}

func TestMigrationSourceMatchesEmbeddedCopy(t *testing.T) {
	root, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "001_initial.sql"))
	if err != nil {
		t.Fatalf("read root migration: %v", err)
	}
	embedded, err := migrations.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatalf("read embedded migration: %v", err)
	}
	if !bytes.Equal(root, embedded) {
		t.Fatal("root migration and embedded migration differ")
	}
}

func TestMigrateAndBootstrapAreIdempotent(t *testing.T) {
	store := openIntegrationStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second migration: %v", err)
	}
	siteID, userID := bootstrapIdentity(t, store)
	if siteID == "" || userID == "" {
		t.Fatalf("empty bootstrap IDs: site=%q user=%q", siteID, userID)
	}
	if err := store.Bootstrap(ctx, "WENCHANG", "Ignored on replay", "UTC", "engineer@example.test", "new-hash", "engineer"); err != nil {
		t.Fatalf("idempotent bootstrap: %v", err)
	}
	var sites, users int
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM sites").Scan(&sites); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&users); err != nil {
		t.Fatal(err)
	}
	if sites != 1 || users != 1 {
		t.Fatalf("bootstrap duplicated rows: sites=%d users=%d", sites, users)
	}
	if err := store.Bootstrap(ctx, "WENCHANG", "Wenchang", "Asia/Shanghai", "engineer@example.test", "hash", "auditor"); err == nil {
		t.Fatal("conflicting bootstrap role should fail")
	}
}

func TestTransactionRollbackAndRestartPersistence(t *testing.T) {
	databaseURL := integrationDatabaseURL(t)
	store := openIntegrationStore(t)
	siteID, userID := bootstrapIdentity(t, store)
	now := time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC)
	campaign := domain.LaunchCampaign{
		ID:        uuid.NewString(),
		SiteID:    siteID,
		Name:      "CZ-12 Seismic Safety",
		Status:    domain.CampaignDraft,
		StartsAt:  now.Add(time.Hour),
		EndsAt:    now.Add(25 * time.Hour),
		Version:   1,
		CreatedBy: userID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	rollbackCause := errors.New("audit sink unavailable")
	err := store.WithTx(context.Background(), func(tx repository.Tx) error {
		if err := tx.InsertCampaign(context.Background(), campaign); err != nil {
			return err
		}
		return rollbackCause
	})
	if !errors.Is(err, rollbackCause) {
		t.Fatalf("rollback cause = %v", err)
	}
	err = store.Read(context.Background(), func(tx repository.Tx) error {
		_, err := tx.Campaign(context.Background(), campaign.ID)
		return err
	})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("rolled-back campaign remained visible: %v", err)
	}
	if err := store.WithTx(context.Background(), func(tx repository.Tx) error {
		return tx.InsertCampaign(context.Background(), campaign)
	}); err != nil {
		t.Fatalf("commit campaign: %v", err)
	}

	store.Close()
	reopened, err := Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer reopened.Close()
	var persisted domain.LaunchCampaign
	if err := reopened.Read(context.Background(), func(tx repository.Tx) error {
		var err error
		persisted, err = tx.Campaign(context.Background(), campaign.ID)
		return err
	}); err != nil {
		t.Fatalf("read campaign after restart: %v", err)
	}
	if persisted.Name != campaign.Name || persisted.Version != campaign.Version {
		t.Fatalf("persisted campaign changed: %+v", persisted)
	}
}

func TestObservationBatchFailureRollsBackEveryRow(t *testing.T) {
	store := openIntegrationStore(t)
	siteID, userID := bootstrapIdentity(t, store)
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 2, 0, 0, 0, time.UTC)
	campaignID, windowID, stationID, runID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := store.pool.Exec(ctx, `
INSERT INTO launch_campaigns(id,site_id,name,status,starts_at,ends_at,version,created_by,created_at,updated_at)
VALUES($1,$2,'Launch vibration campaign','active',$4,$5,1,$3,$4,$4)`,
		campaignID, siteID, userID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed campaign: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO launch_windows(id,campaign_id,pad_code,starts_at,ends_at,status,version,created_at,updated_at)
VALUES($1,$2,'PAD-2',$3,$4,'running',1,$3,$3)`,
		windowID, campaignID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed launch window: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sensor_stations(id,site_id,code,status,capabilities,calibration_due,version,created_at,updated_at)
VALUES($1,$2,'SEISMIC-7','ready',ARRAY['vibration'],$4,1,$3,$3)`,
		stationID, siteID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed station: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO monitoring_runs(id,window_id,station_id,status,owner,lease_until,attempts,last_error,version,started_at,created_at,updated_at)
VALUES($1,$2,$3,'running','worker-a',$5,1,'',2,$4,$4,$4)`,
		runID, windowID, stationID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed monitoring run: %v", err)
	}
	observations := []domain.Observation{
		{ID: uuid.NewString(), RunID: runID, BatchKey: "telemetry-9", Sequence: 1, ObservedAt: now.Add(time.Hour), PeakVelocity: 2.1, Quality: "verified", Payload: []byte("first"), CreatedAt: now},
		{ID: uuid.NewString(), RunID: runID, BatchKey: "telemetry-9", Sequence: 1, ObservedAt: now.Add(2 * time.Hour), PeakVelocity: 2.2, Quality: "verified", Payload: []byte("duplicate"), CreatedAt: now},
	}
	err := store.WithTx(ctx, func(tx repository.Tx) error {
		return tx.InsertObservationBatch(ctx, observations)
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate batch error = %v", err)
	}
	var count int
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM seismic_observations WHERE run_id=$1", runID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("partial observation batch committed %d rows", count)
	}
}

func TestConcurrentWorkersClaimJobExclusively(t *testing.T) {
	store := openIntegrationStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := store.WithTx(ctx, func(tx repository.Tx) error {
		return tx.EnqueueJob(ctx, "notify_anomaly", "anomaly-44", now)
	}); err != nil {
		t.Fatalf("enqueue job: %v", err)
	}

	start := make(chan struct{})
	type result struct {
		job domain.BackgroundJob
		err error
	}
	results := make(chan result, 2)
	var wait sync.WaitGroup
	for _, owner := range []string{"worker-east", "worker-west"} {
		wait.Add(1)
		go func(owner string) {
			defer wait.Done()
			<-start
			var claimed domain.BackgroundJob
			err := store.WithTx(ctx, func(tx repository.Tx) error {
				var err error
				claimed, err = tx.ClaimJob(ctx, owner, now, now.Add(time.Minute))
				return err
			})
			results <- result{job: claimed, err: err}
		}(owner)
	}
	close(start)
	wait.Wait()
	close(results)

	successes := 0
	var winner domain.BackgroundJob
	for result := range results {
		if result.err == nil {
			successes++
			winner = result.job
		}
	}
	if successes != 1 {
		t.Fatalf("successful claims = %d, want 1", successes)
	}
	if winner.Status != domain.JobClaimed || winner.Attempts != 1 || winner.Owner == "" {
		t.Fatalf("invalid winning claim: %+v", winner)
	}
	var owner, status string
	var attempts int
	if err := store.pool.QueryRow(ctx, "SELECT owner,status,attempts FROM background_jobs WHERE id=$1", winner.ID).Scan(&owner, &status, &attempts); err != nil {
		t.Fatal(err)
	}
	if owner != winner.Owner || status != string(domain.JobClaimed) || attempts != 1 {
		t.Fatalf("persisted claim = owner %q status %q attempts %d", owner, status, attempts)
	}
}

func TestConcurrentCalibrationStartHasSingleOwner(t *testing.T) {
	store := openIntegrationStore(t)
	siteID, userID := bootstrapIdentity(t, store)
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 4, 0, 0, 0, time.UTC)
	stationID := uuid.NewString()
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sensor_stations(id,site_id,code,status,capabilities,calibration_due,version,created_at,updated_at)
VALUES($1,$2,'CAL-OWNERSHIP','ready',ARRAY['vibration'],$3,1,$4,$4)`,
		stationID, siteID, now.Add(time.Hour), now); err != nil {
		t.Fatalf("seed station: %v", err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for index := 0; index < 2; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			<-start
			startedAt := now.Add(time.Duration(index) * time.Second)
			run := domain.CalibrationRun{
				ID: uuid.NewString(), StationID: stationID, StationVersion: 1,
				Status: domain.CalibrationRunning, StartedAt: &startedAt,
				CreatedBy: userID, CreatedAt: startedAt,
			}
			results <- store.WithTx(ctx, func(tx repository.Tx) error {
				return tx.InsertCalibration(ctx, run)
			})
		}(index)
	}
	close(start)
	wait.Wait()
	close(results)

	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, domain.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected calibration result: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("calibration outcomes: success=%d conflict=%d", successes, conflicts)
	}
	var runCount, version int
	var status string
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM calibration_runs WHERE station_id=$1", stationID).Scan(&runCount); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, "SELECT status,version FROM sensor_stations WHERE id=$1", stationID).Scan(&status, &version); err != nil {
		t.Fatal(err)
	}
	if runCount != 1 || status != string(domain.StationCalibrating) || version != 2 {
		t.Fatalf("station ownership inconsistent: runs=%d status=%s version=%d", runCount, status, version)
	}
}

func TestListAnomaliesFiltersSiteAndUsesStableKeysetOrder(t *testing.T) {
	store := openIntegrationStore(t)
	siteID, userID := bootstrapIdentity(t, store)
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 5, 0, 0, 0, time.UTC)
	otherSiteID, otherUserID := uuid.NewString(), uuid.NewString()
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sites(id,code,name,timezone,created_at) VALUES($1,'JIUQUAN','Jiuquan Site','Asia/Shanghai',$2)`,
		otherSiteID, now); err != nil {
		t.Fatalf("seed second site: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO users(id,email,password_hash,role,site_id,active,created_at)
VALUES($1,'other@example.test','hash','engineer',$2,true,$3)`,
		otherUserID, otherSiteID, now); err != nil {
		t.Fatalf("seed second user: %v", err)
	}
	type graph struct {
		siteID, userID string
		campaignID     string
		windowID       string
		stationID      string
		runID          string
		observationID  string
	}
	seedGraph := func(prefix string, graph graph) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, `
INSERT INTO launch_campaigns(id,site_id,name,status,starts_at,ends_at,version,created_by,created_at,updated_at)
VALUES($1,$2,$3,'active',$5,$6,1,$4,$5,$5)`,
			graph.campaignID, graph.siteID, prefix+" campaign", graph.userID,
			now.Add(-time.Hour), now.Add(time.Hour)); err != nil {
			t.Fatalf("seed %s campaign: %v", prefix, err)
		}
		if _, err := store.pool.Exec(ctx, `
INSERT INTO launch_windows(id,campaign_id,pad_code,starts_at,ends_at,status,version,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,'running',1,$4,$4)`,
			graph.windowID, graph.campaignID, prefix+"-PAD", now.Add(-time.Hour), now.Add(time.Hour)); err != nil {
			t.Fatalf("seed %s window: %v", prefix, err)
		}
		if _, err := store.pool.Exec(ctx, `
INSERT INTO sensor_stations(id,site_id,code,status,capabilities,calibration_due,version,created_at,updated_at)
VALUES($1,$2,$3,'ready',ARRAY['vibration'],$5,1,$4,$4)`,
			graph.stationID, graph.siteID, prefix+"-STATION", now.Add(-time.Hour), now.Add(time.Hour)); err != nil {
			t.Fatalf("seed %s station: %v", prefix, err)
		}
		if _, err := store.pool.Exec(ctx, `
INSERT INTO monitoring_runs(id,window_id,station_id,status,owner,attempts,last_error,version,created_at,updated_at)
VALUES($1,$2,$3,'running','owner',1,'',2,$4,$4)`,
			graph.runID, graph.windowID, graph.stationID, now.Add(-time.Hour)); err != nil {
			t.Fatalf("seed %s run: %v", prefix, err)
		}
		if _, err := store.pool.Exec(ctx, `
INSERT INTO seismic_observations(id,run_id,batch_key,sequence,observed_at,peak_velocity,quality,payload,created_at)
VALUES($1,$2,$3,1,$4,1.2,'verified',$5,$4)`,
			graph.observationID, graph.runID, prefix+"-batch", now.Add(-30*time.Minute), []byte("wave")); err != nil {
			t.Fatalf("seed %s observation: %v", prefix, err)
		}
	}
	local := graph{
		siteID: siteID, userID: userID, campaignID: uuid.NewString(), windowID: uuid.NewString(),
		stationID: uuid.NewString(), runID: uuid.NewString(), observationID: uuid.NewString(),
	}
	other := graph{
		siteID: otherSiteID, userID: otherUserID, campaignID: uuid.NewString(), windowID: uuid.NewString(),
		stationID: uuid.NewString(), runID: uuid.NewString(), observationID: uuid.NewString(),
	}
	seedGraph("local", local)
	seedGraph("other", other)
	localIDs := []string{
		"00000000-0000-4000-8000-000000000003",
		"00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000001",
	}
	for index, id := range localIDs {
		createdAt := now.Add(-time.Duration(index+1) * time.Minute)
		if index < 2 {
			createdAt = now.Add(-time.Minute)
		}
		observationID := uuid.NewString()
		if _, err := store.pool.Exec(ctx, `
INSERT INTO seismic_observations(id,run_id,batch_key,sequence,observed_at,peak_velocity,quality,payload,created_at)
VALUES($1,$2,$3,$4,$5,1.2,'verified',$6,$5)`,
			observationID, local.runID, "local-list", index+2, createdAt, []byte("wave")); err != nil {
			t.Fatalf("seed local observation %d: %v", index, err)
		}
		if _, err := store.pool.Exec(ctx, `
INSERT INTO anomalies(id,run_id,observation_id,severity,status,required_reviews,completed_reviews,deadline,version,created_at,updated_at)
VALUES($1,$2,$3,'high','open',2,0,$4,1,$5,$5)`,
			id, local.runID, observationID, now.Add(time.Hour), createdAt); err != nil {
			t.Fatalf("seed local anomaly %d: %v", index, err)
		}
	}
	otherObservation := other.observationID
	if _, err := store.pool.Exec(ctx, `
INSERT INTO anomalies(id,run_id,observation_id,severity,status,required_reviews,completed_reviews,deadline,version,created_at,updated_at)
VALUES($1,$2,$3,'high','open',2,0,$4,1,$5,$5)`,
		uuid.NewString(), other.runID, otherObservation, now.Add(time.Hour), now.Add(-30*time.Second)); err != nil {
		t.Fatalf("seed cross-site anomaly: %v", err)
	}

	query := repository.AnomalyListQuery{
		SiteID: siteID, Status: domain.AnomalyOpen, Severity: domain.SeverityHigh,
		Snapshot: now, Limit: 2,
	}
	var first []domain.Anomaly
	if err := store.Read(ctx, func(tx repository.Tx) error {
		var err error
		first, err = tx.ListAnomalies(ctx, query)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].ID != localIDs[0] || first[1].ID != localIDs[1] {
		t.Fatalf("first keyset page = %+v", first)
	}
	query.BeforeCreatedAt = &first[1].CreatedAt
	query.BeforeID = first[1].ID
	var second []domain.Anomaly
	if err := store.Read(ctx, func(tx repository.Tx) error {
		var err error
		second, err = tx.ListAnomalies(ctx, query)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].ID != localIDs[2] {
		t.Fatalf("second keyset page = %+v", second)
	}
}

func TestCancelledContextDoesNotStartTransaction(t *testing.T) {
	store := openIntegrationStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := store.WithTx(ctx, func(repository.Tx) error {
		return fmt.Errorf("callback should not run")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled transaction error = %v", err)
	}
}

func TestMapErrorClassifiesPostgresFailures(t *testing.T) {
	tests := []struct {
		code string
		want error
	}{
		{code: "23505", want: domain.ErrConflict},
		{code: "23P01", want: domain.ErrConflict},
		{code: "40001", want: domain.ErrConflict},
		{code: "40P01", want: domain.ErrConflict},
		{code: "23503", want: domain.ErrValidation},
		{code: "23514", want: domain.ErrValidation},
		{code: "23502", want: domain.ErrValidation},
	}
	for _, test := range tests {
		t.Run(test.code, func(t *testing.T) {
			err := mapError(&pgconn.PgError{Code: test.code, Message: "database rejected operation"})
			if !errors.Is(err, test.want) {
				t.Fatalf("mapError(%s) = %v", test.code, err)
			}
		})
	}
}
