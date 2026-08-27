package service

import (
	"context"
	"errors"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	"testing"
	"time"
)

type notifyFailureStore struct {
	*fakeStore
	failure error
}

func (s *notifyFailureStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	return s.fakeStore.WithTx(ctx, func(tx repository.Tx) error { return fn(&notifyFailureTx{Tx: tx, failure: s.failure}) })
}

type notifyFailureTx struct {
	repository.Tx
	failure error
}

func (tx *notifyFailureTx) EnqueueJob(context.Context, string, string, time.Time) error {
	return tx.failure
}
func TestAnomalyNotificationFailureRollsBackOpening(t *testing.T) {
	now := time.Date(2026, 8, 27, 14, 0, 0, 0, time.UTC)
	base := newFakeStore()
	base.data.campaigns["campaign-1"] = domain.LaunchCampaign{ID: "campaign-1", SiteID: "site-1"}
	base.data.windows["window-1"] = domain.LaunchWindow{ID: "window-1", CampaignID: "campaign-1"}
	base.data.monitoring["run-1"] = domain.MonitoringRun{ID: "run-1", WindowID: "window-1"}
	base.data.observations["observation-1"] = domain.Observation{ID: "observation-1", RunID: "run-1"}
	store := &notifyFailureStore{fakeStore: base, failure: errors.New("notification queue unavailable")}
	service := NewAnomalyService(store, func() time.Time { return now })
	if _, err := service.Open(serviceContext(domain.RoleOperator), "observation-1", domain.SeverityHigh, now.Add(time.Hour)); err == nil {
		t.Fatal("expected notification enqueue failure")
	}
	if len(store.data.anomalies) != 0 || len(store.data.audits) != 0 {
		t.Fatalf("anomaly opening leaked after notification failure: anomalies=%+v audits=%+v", store.data.anomalies, store.data.audits)
	}
}
