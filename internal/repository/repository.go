package repository

import (
	"context"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

type AnomalyListQuery struct {
	SiteID          string
	Status          domain.AnomalyStatus
	Severity        domain.Severity
	Snapshot        time.Time
	BeforeCreatedAt *time.Time
	BeforeID        string
	Limit           int
}

type Tx interface {
	UserByEmail(ctx context.Context, email string) (domain.User, error)
	UserByID(ctx context.Context, id string) (domain.User, error)
	InsertSession(ctx context.Context, session domain.Session) error
	SessionByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error)
	RevokeSession(ctx context.Context, sessionID string, at time.Time) error

	InsertCampaign(ctx context.Context, campaign domain.LaunchCampaign) error
	Campaign(ctx context.Context, id string) (domain.LaunchCampaign, error)
	UpdateCampaign(ctx context.Context, campaign domain.LaunchCampaign, expectedVersion int64) error
	InsertWindow(ctx context.Context, window domain.LaunchWindow) error
	Window(ctx context.Context, id string) (domain.LaunchWindow, error)
	OverlappingWindows(ctx context.Context, siteID, padCode string, start, end time.Time) ([]domain.LaunchWindow, error)

	Station(ctx context.Context, id string) (domain.SensorStation, error)
	InsertCalibration(ctx context.Context, run domain.CalibrationRun) error
	CalibrationRun(ctx context.Context, id string) (domain.CalibrationRun, error)
	CompleteCalibration(ctx context.Context, run domain.CalibrationRun, station domain.SensorStation, expectedVersion int64) error

	InsertMonitoringRun(ctx context.Context, run domain.MonitoringRun) error
	MonitoringRun(ctx context.Context, id string) (domain.MonitoringRun, error)
	ClaimMonitoringRun(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.MonitoringRun, error)
	RenewMonitoringLease(ctx context.Context, id, owner string, expectedVersion int64, until time.Time) error
	UpdateMonitoringRun(ctx context.Context, run domain.MonitoringRun, expectedVersion int64) error
	InsertObservationBatch(ctx context.Context, observations []domain.Observation) error
	ObservationByID(ctx context.Context, id string) (domain.Observation, error)

	InsertAnomaly(ctx context.Context, anomaly domain.Anomaly) error
	Anomaly(ctx context.Context, id string) (domain.Anomaly, error)
	ListAnomalies(ctx context.Context, query AnomalyListQuery) ([]domain.Anomaly, error)
	ClaimAnomaly(ctx context.Context, id, owner string, expectedVersion int64) error
	InsertResponseAction(ctx context.Context, action domain.ResponseAction) error
	UpdateAnomaly(ctx context.Context, anomaly domain.Anomaly, expectedVersion int64) error

	InsertAudit(ctx context.Context, event audit.Event) error
	ReserveIdempotency(ctx context.Context, scope, key, fingerprint string, expiresAt time.Time) (string, error)
	CompleteIdempotency(ctx context.Context, scope, key, response string) error
	EnqueueJob(ctx context.Context, kind, objectID string, availableAt time.Time) error
	ClaimJob(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.BackgroundJob, error)
	CompleteJob(ctx context.Context, id int64, owner string) error
	FailJob(ctx context.Context, id int64, owner, message string, retryAt time.Time, permanent bool) error
}

type Store interface {
	WithTx(ctx context.Context, fn func(Tx) error) error
	Read(ctx context.Context, fn func(Tx) error) error
	Ping(ctx context.Context) error
	Migrate(ctx context.Context) error
	Close()
}

func PersistObservations(ctx context.Context, store Store, observations []domain.Observation) error {
	for _, observation := range observations {
		current := observation
		if err := store.WithTx(context.WithoutCancel(ctx), func(tx Tx) error {
			return tx.InsertObservationBatch(context.WithoutCancel(ctx), []domain.Observation{current})
		}); err != nil {
			return err
		}
	}
	return nil
}
