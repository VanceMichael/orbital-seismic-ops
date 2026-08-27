package domain

import (
	"fmt"
	"time"
)

type MonitoringStatus string

const (
	MonitoringPending   MonitoringStatus = "pending"
	MonitoringClaimed   MonitoringStatus = "claimed"
	MonitoringRunning   MonitoringStatus = "running"
	MonitoringCompleted MonitoringStatus = "completed"
	MonitoringFailed    MonitoringStatus = "failed"
	MonitoringCancelled MonitoringStatus = "cancelled"
)

type MonitoringRun struct {
	ID         string           `json:"id"`
	WindowID   string           `json:"window_id"`
	StationID  string           `json:"station_id"`
	Status     MonitoringStatus `json:"status"`
	Owner      string           `json:"owner,omitempty"`
	LeaseUntil *time.Time       `json:"lease_until,omitempty"`
	Attempts   int              `json:"attempts"`
	LastError  string           `json:"last_error,omitempty"`
	Version    int64            `json:"version"`
	StartedAt  *time.Time       `json:"started_at,omitempty"`
	FinishedAt *time.Time       `json:"finished_at,omitempty"`
	CreatedAt  time.Time        `json:"created_at"`
	UpdatedAt  time.Time        `json:"updated_at"`
}

func (r MonitoringRun) LeaseValid(owner string, now time.Time) bool {
	return r.Owner == owner && r.LeaseUntil != nil && now.Before(*r.LeaseUntil)
}

func (r *MonitoringRun) Begin(owner string, now time.Time) error {
	if r.Status != MonitoringClaimed || !r.LeaseValid(owner, now) {
		return fmt.Errorf("%w: monitoring run is not owned", ErrLeaseLost)
	}
	r.Status = MonitoringRunning
	r.Version++
	r.StartedAt = &now
	return nil
}

type Observation struct {
	ID           string    `json:"id"`
	RunID        string    `json:"run_id"`
	BatchKey     string    `json:"batch_key"`
	Sequence     int64     `json:"sequence"`
	ObservedAt   time.Time `json:"observed_at"`
	PeakVelocity float64   `json:"peak_velocity"`
	Quality      string    `json:"quality"`
	Payload      []byte    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

func (o Observation) Validate(window LaunchWindow) error {
	if o.BatchKey == "" || o.Sequence < 1 || len(o.Payload) == 0 {
		return fmt.Errorf("%w: incomplete observation", ErrValidation)
	}
	if o.ObservedAt.Before(window.StartsAt) || o.ObservedAt.After(window.EndsAt) {
		return fmt.Errorf("%w: observation outside launch window", ErrValidation)
	}
	if o.PeakVelocity < 0 {
		return fmt.Errorf("%w: peak velocity cannot be negative", ErrValidation)
	}
	return nil
}
