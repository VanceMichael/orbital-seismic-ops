package service

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/audit"
	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

type fakeStore struct {
	mu      sync.Mutex
	data    *fakeTx
	pingErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{data: newFakeTx()}
}

func newFakeTx() *fakeTx {
	return &fakeTx{
		users:        map[string]domain.User{},
		sessions:     map[string]domain.Session{},
		campaigns:    map[string]domain.LaunchCampaign{},
		windows:      map[string]domain.LaunchWindow{},
		stations:     map[string]domain.SensorStation{},
		calibrations: map[string]domain.CalibrationRun{},
		monitoring:   map[string]domain.MonitoringRun{},
		observations: map[string]domain.Observation{},
		anomalies:    map[string]domain.Anomaly{},
		actions:      map[string]domain.ResponseAction{},
		idempotency:  map[string]fakeIdempotency{},
		jobs:         map[int64]domain.BackgroundJob{},
		nextJobID:    1,
	}
}

func (s *fakeStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	working := s.data.clone()
	if err := fn(working); err != nil {
		return err
	}
	s.data = working
	return nil
}

func (s *fakeStore) Read(ctx context.Context, fn func(repository.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(s.data.clone())
}

func (s *fakeStore) Ping(context.Context) error    { return s.pingErr }
func (s *fakeStore) Migrate(context.Context) error { return nil }
func (s *fakeStore) Close()                        {}

type fakeIdempotency struct {
	fingerprint string
	response    string
	expiresAt   time.Time
}

type fakeTx struct {
	users                   map[string]domain.User
	sessions                map[string]domain.Session
	campaigns               map[string]domain.LaunchCampaign
	windows                 map[string]domain.LaunchWindow
	stations                map[string]domain.SensorStation
	calibrations            map[string]domain.CalibrationRun
	monitoring              map[string]domain.MonitoringRun
	observations            map[string]domain.Observation
	anomalies               map[string]domain.Anomaly
	actions                 map[string]domain.ResponseAction
	audits                  []audit.Event
	idempotency             map[string]fakeIdempotency
	jobs                    map[int64]domain.BackgroundJob
	nextJobID               int64
	failInsertAudit         error
	failInsertObservationAt int
}

func (tx *fakeTx) clone() *fakeTx {
	copyTx := newFakeTx()
	copyTx.nextJobID = tx.nextJobID
	copyTx.failInsertAudit = tx.failInsertAudit
	copyTx.failInsertObservationAt = tx.failInsertObservationAt
	for key, value := range tx.users {
		copyTx.users[key] = value
	}
	for key, value := range tx.sessions {
		copyTx.sessions[key] = value
	}
	for key, value := range tx.campaigns {
		copyTx.campaigns[key] = value
	}
	for key, value := range tx.windows {
		copyTx.windows[key] = value
	}
	for key, value := range tx.stations {
		value.Capabilities = append([]string(nil), value.Capabilities...)
		copyTx.stations[key] = value
	}
	for key, value := range tx.calibrations {
		copyTx.calibrations[key] = value
	}
	for key, value := range tx.monitoring {
		copyTx.monitoring[key] = value
	}
	for key, value := range tx.observations {
		value.Payload = append([]byte(nil), value.Payload...)
		copyTx.observations[key] = value
	}
	for key, value := range tx.anomalies {
		copyTx.anomalies[key] = value
	}
	for key, value := range tx.actions {
		copyTx.actions[key] = value
	}
	copyTx.audits = append([]audit.Event(nil), tx.audits...)
	for key, value := range tx.idempotency {
		copyTx.idempotency[key] = value
	}
	for key, value := range tx.jobs {
		copyTx.jobs[key] = value
	}
	return copyTx
}

func (tx *fakeTx) UserByEmail(_ context.Context, email string) (domain.User, error) {
	for _, user := range tx.users {
		if user.Email == email {
			return user, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}

func (tx *fakeTx) UserByID(_ context.Context, id string) (domain.User, error) {
	value, ok := tx.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return value, nil
}

func (tx *fakeTx) InsertSession(_ context.Context, session domain.Session) error {
	for _, current := range tx.sessions {
		if current.TokenHash == session.TokenHash {
			return domain.ErrConflict
		}
	}
	tx.sessions[session.ID] = session
	return nil
}

func (tx *fakeTx) SessionByTokenHash(_ context.Context, tokenHash string) (domain.Session, error) {
	for _, session := range tx.sessions {
		if session.TokenHash == tokenHash {
			return session, nil
		}
	}
	return domain.Session{}, domain.ErrNotFound
}

func (tx *fakeTx) RevokeSession(_ context.Context, id string, at time.Time) error {
	session, ok := tx.sessions[id]
	if !ok {
		return domain.ErrNotFound
	}
	if session.RevokedAt != nil {
		return domain.ErrConflict
	}
	session.RevokedAt = &at
	tx.sessions[id] = session
	return nil
}

func (tx *fakeTx) InsertCampaign(_ context.Context, campaign domain.LaunchCampaign) error {
	if _, ok := tx.campaigns[campaign.ID]; ok {
		return domain.ErrConflict
	}
	tx.campaigns[campaign.ID] = campaign
	return nil
}

func (tx *fakeTx) Campaign(_ context.Context, id string) (domain.LaunchCampaign, error) {
	value, ok := tx.campaigns[id]
	if !ok {
		return domain.LaunchCampaign{}, domain.ErrNotFound
	}
	return value, nil
}

func (tx *fakeTx) UpdateCampaign(_ context.Context, campaign domain.LaunchCampaign, expected int64) error {
	current, ok := tx.campaigns[campaign.ID]
	if !ok {
		return domain.ErrNotFound
	}
	if current.Version != expected {
		return domain.ErrConflict
	}
	tx.campaigns[campaign.ID] = campaign
	return nil
}

func (tx *fakeTx) InsertWindow(_ context.Context, window domain.LaunchWindow) error {
	if _, ok := tx.windows[window.ID]; ok {
		return domain.ErrConflict
	}
	tx.windows[window.ID] = window
	return nil
}

func (tx *fakeTx) Window(_ context.Context, id string) (domain.LaunchWindow, error) {
	value, ok := tx.windows[id]
	if !ok {
		return domain.LaunchWindow{}, domain.ErrNotFound
	}
	return value, nil
}

func (tx *fakeTx) OverlappingWindows(_ context.Context, siteID, pad string, start, end time.Time) ([]domain.LaunchWindow, error) {
	result := []domain.LaunchWindow{}
	for _, window := range tx.windows {
		campaign := tx.campaigns[window.CampaignID]
		if campaign.SiteID != siteID || window.PadCode != pad || window.Status == domain.WindowClosed || window.Status == domain.WindowCancelled {
			continue
		}
		if start.Before(window.EndsAt) && window.StartsAt.Before(end) {
			result = append(result, window)
		}
	}
	return result, nil
}

func (tx *fakeTx) Station(_ context.Context, id string) (domain.SensorStation, error) {
	value, ok := tx.stations[id]
	if !ok {
		return domain.SensorStation{}, domain.ErrNotFound
	}
	value.Capabilities = append([]string(nil), value.Capabilities...)
	return value, nil
}

func (tx *fakeTx) InsertCalibration(_ context.Context, run domain.CalibrationRun) error {
	station, ok := tx.stations[run.StationID]
	if !ok {
		return domain.ErrNotFound
	}
	if station.Version != run.StationVersion {
		return domain.ErrConflict
	}
	station.Status = domain.StationCalibrating
	station.Version++
	tx.stations[station.ID] = station
	tx.calibrations[run.ID] = run
	return nil
}

func (tx *fakeTx) CalibrationRun(_ context.Context, id string) (domain.CalibrationRun, error) {
	value, ok := tx.calibrations[id]
	if !ok {
		return domain.CalibrationRun{}, domain.ErrNotFound
	}
	return value, nil
}

func (tx *fakeTx) CompleteCalibration(_ context.Context, run domain.CalibrationRun, station domain.SensorStation, expected int64) error {
	current, ok := tx.stations[station.ID]
	if !ok {
		return domain.ErrNotFound
	}
	if current.Version != expected+1 {
		return domain.ErrConflict
	}
	tx.calibrations[run.ID] = run
	tx.stations[station.ID] = station
	return nil
}

func (tx *fakeTx) InsertMonitoringRun(_ context.Context, run domain.MonitoringRun) error {
	for _, current := range tx.monitoring {
		if current.WindowID == run.WindowID && current.StationID == run.StationID {
			return domain.ErrConflict
		}
	}
	tx.monitoring[run.ID] = run
	return nil
}

func (tx *fakeTx) MonitoringRun(_ context.Context, id string) (domain.MonitoringRun, error) {
	value, ok := tx.monitoring[id]
	if !ok {
		return domain.MonitoringRun{}, domain.ErrNotFound
	}
	return value, nil
}

func (tx *fakeTx) ClaimMonitoringRun(_ context.Context, owner string, now, until time.Time) (domain.MonitoringRun, error) {
	for id, run := range tx.monitoring {
		available := run.Status == domain.MonitoringPending || (run.Status == domain.MonitoringClaimed && run.LeaseUntil != nil && !run.LeaseUntil.After(now))
		if !available {
			continue
		}
		run.Status, run.Owner, run.LeaseUntil = domain.MonitoringClaimed, owner, &until
		run.Attempts++
		run.Version++
		run.UpdatedAt = now
		tx.monitoring[id] = run
		return run, nil
	}
	return domain.MonitoringRun{}, domain.ErrNotFound
}

func (tx *fakeTx) RenewMonitoringLease(_ context.Context, id, owner string, expected int64, until time.Time) error {
	run, ok := tx.monitoring[id]
	if !ok {
		return domain.ErrNotFound
	}
	if run.Owner != owner || run.Version != expected {
		return domain.ErrLeaseLost
	}
	run.LeaseUntil = &until
	run.Version++
	tx.monitoring[id] = run
	return nil
}

func (tx *fakeTx) UpdateMonitoringRun(_ context.Context, run domain.MonitoringRun, expected int64) error {
	current, ok := tx.monitoring[run.ID]
	if !ok {
		return domain.ErrNotFound
	}
	if current.Version != expected {
		return domain.ErrConflict
	}
	tx.monitoring[run.ID] = run
	return nil
}

func (tx *fakeTx) InsertObservationBatch(_ context.Context, observations []domain.Observation) error {
	for index, observation := range observations {
		if tx.failInsertObservationAt > 0 && index+1 == tx.failInsertObservationAt {
			return fmt.Errorf("observation storage failed")
		}
		for _, existing := range tx.observations {
			if existing.RunID == observation.RunID && existing.BatchKey == observation.BatchKey && existing.Sequence == observation.Sequence {
				return domain.ErrConflict
			}
		}
		tx.observations[observation.ID] = observation
	}
	return nil
}

func (tx *fakeTx) ObservationByID(_ context.Context, id string) (domain.Observation, error) {
	value, ok := tx.observations[id]
	if !ok {
		return domain.Observation{}, domain.ErrNotFound
	}
	value.Payload = append([]byte(nil), value.Payload...)
	return value, nil
}

func (tx *fakeTx) InsertAnomaly(_ context.Context, anomaly domain.Anomaly) error {
	for _, existing := range tx.anomalies {
		if existing.ObservationID == anomaly.ObservationID {
			return domain.ErrConflict
		}
	}
	tx.anomalies[anomaly.ID] = anomaly
	return nil
}

func (tx *fakeTx) Anomaly(_ context.Context, id string) (domain.Anomaly, error) {
	value, ok := tx.anomalies[id]
	if !ok {
		return domain.Anomaly{}, domain.ErrNotFound
	}
	return value, nil
}

func (tx *fakeTx) ListAnomalies(_ context.Context, query repository.AnomalyListQuery) ([]domain.Anomaly, error) {
	values := make([]domain.Anomaly, 0)
	for _, anomaly := range tx.anomalies {
		run, ok := tx.monitoring[anomaly.RunID]
		if !ok {
			continue
		}
		window, ok := tx.windows[run.WindowID]
		if !ok {
			continue
		}
		campaign, ok := tx.campaigns[window.CampaignID]
		if !ok || campaign.SiteID != query.SiteID {
			continue
		}
		if query.Status != "" && anomaly.Status != query.Status {
			continue
		}
		if query.Severity != "" && anomaly.Severity != query.Severity {
			continue
		}
		if anomaly.CreatedAt.After(query.Snapshot) {
			continue
		}
		if query.BeforeCreatedAt != nil {
			if anomaly.CreatedAt.After(*query.BeforeCreatedAt) ||
				(anomaly.CreatedAt.Equal(*query.BeforeCreatedAt) && anomaly.ID >= query.BeforeID) {
				continue
			}
		}
		values = append(values, anomaly)
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].CreatedAt.Equal(values[j].CreatedAt) {
			return values[i].ID > values[j].ID
		}
		return values[i].CreatedAt.After(values[j].CreatedAt)
	})
	if len(values) > query.Limit {
		values = values[:query.Limit]
	}
	return values, nil
}

func (tx *fakeTx) ClaimAnomaly(_ context.Context, id, owner string, expected int64) error {
	anomaly, ok := tx.anomalies[id]
	if !ok {
		return domain.ErrNotFound
	}
	if anomaly.Version != expected || anomaly.Status != domain.AnomalyOpen || anomaly.OwnerID != "" {
		return domain.ErrConflict
	}
	anomaly.Status, anomaly.OwnerID = domain.AnomalyClaimed, owner
	anomaly.Version++
	tx.anomalies[id] = anomaly
	return nil
}

func (tx *fakeTx) InsertResponseAction(_ context.Context, action domain.ResponseAction) error {
	tx.actions[action.ID] = action
	return nil
}

func (tx *fakeTx) UpdateAnomaly(_ context.Context, anomaly domain.Anomaly, expected int64) error {
	current, ok := tx.anomalies[anomaly.ID]
	if !ok {
		return domain.ErrNotFound
	}
	if current.Version != expected {
		return domain.ErrConflict
	}
	tx.anomalies[anomaly.ID] = anomaly
	return nil
}

func (tx *fakeTx) InsertAudit(_ context.Context, event audit.Event) error {
	if tx.failInsertAudit != nil {
		return tx.failInsertAudit
	}
	tx.audits = append(tx.audits, event)
	return nil
}

func (tx *fakeTx) ReserveIdempotency(_ context.Context, scope, key, fingerprint string, expires time.Time) (string, error) {
	id := scope + "\x00" + key
	value, exists := tx.idempotency[id]
	if exists {
		if value.fingerprint != fingerprint {
			return "", domain.ErrConflict
		}
		return value.response, nil
	}
	tx.idempotency[id] = fakeIdempotency{fingerprint: fingerprint, expiresAt: expires}
	return "", nil
}

func (tx *fakeTx) CompleteIdempotency(_ context.Context, scope, key, response string) error {
	id := scope + "\x00" + key
	value, exists := tx.idempotency[id]
	if !exists || value.response != "" {
		return domain.ErrConflict
	}
	value.response = response
	tx.idempotency[id] = value
	return nil
}

func (tx *fakeTx) EnqueueJob(_ context.Context, kind, objectID string, available time.Time) error {
	for _, job := range tx.jobs {
		if job.Kind == kind && job.ObjectID == objectID {
			return nil
		}
	}
	id := tx.nextJobID
	tx.nextJobID++
	tx.jobs[id] = domain.BackgroundJob{ID: id, Kind: kind, ObjectID: objectID, Status: domain.JobPending, AvailableAt: available, CreatedAt: available, UpdatedAt: available}
	return nil
}

func (tx *fakeTx) ClaimJob(_ context.Context, owner string, now, until time.Time) (domain.BackgroundJob, error) {
	for id, job := range tx.jobs {
		available := !job.AvailableAt.After(now) && (job.Status == domain.JobPending || (job.Status == domain.JobClaimed && job.LeaseUntil != nil && !job.LeaseUntil.After(now)))
		if !available {
			continue
		}
		job.Status, job.Owner, job.LeaseUntil = domain.JobClaimed, owner, &until
		job.Attempts++
		job.UpdatedAt = now
		tx.jobs[id] = job
		return job, nil
	}
	return domain.BackgroundJob{}, domain.ErrNotFound
}

func (tx *fakeTx) CompleteJob(_ context.Context, id int64, owner string) error {
	job, ok := tx.jobs[id]
	if !ok || job.Owner != owner || job.Status != domain.JobClaimed {
		return domain.ErrLeaseLost
	}
	job.Status, job.Owner, job.LeaseUntil = domain.JobCompleted, "", nil
	tx.jobs[id] = job
	return nil
}

func (tx *fakeTx) FailJob(_ context.Context, id int64, owner, message string, retry time.Time, permanent bool) error {
	job, ok := tx.jobs[id]
	if !ok || job.Owner != owner {
		return domain.ErrLeaseLost
	}
	job.Status, job.Owner, job.LeaseUntil, job.LastError, job.AvailableAt = domain.JobPending, "", nil, message, retry
	if permanent {
		job.Status = domain.JobFailed
	}
	tx.jobs[id] = job
	return nil
}
