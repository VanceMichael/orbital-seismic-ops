package domain

import (
	"fmt"
	"time"
)

type Severity string

const (
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

type AnomalyStatus string

const (
	AnomalyOpen       AnomalyStatus = "open"
	AnomalyClaimed    AnomalyStatus = "claimed"
	AnomalyMitigating AnomalyStatus = "mitigating"
	AnomalyResolved   AnomalyStatus = "resolved"
	AnomalyClosed     AnomalyStatus = "closed"
	AnomalyEscalated  AnomalyStatus = "escalated"
)

type Anomaly struct {
	ID               string        `json:"id"`
	RunID            string        `json:"run_id"`
	ObservationID    string        `json:"observation_id"`
	Severity         Severity      `json:"severity"`
	Status           AnomalyStatus `json:"status"`
	OwnerID          string        `json:"owner_id,omitempty"`
	RequiredReviews  int           `json:"required_reviews"`
	CompletedReviews int           `json:"completed_reviews"`
	Deadline         time.Time     `json:"deadline"`
	Version          int64         `json:"version"`
	CreatedAt        time.Time     `json:"created_at"`
	UpdatedAt        time.Time     `json:"updated_at"`
}

func (a Anomaly) CanClose() error {
	if a.Status != AnomalyResolved {
		return fmt.Errorf("%w: anomaly must be resolved", ErrInvalidTransition)
	}
	if a.CompletedReviews < a.RequiredReviews {
		return fmt.Errorf("%w: anomaly needs %d more reviews", ErrConflict, a.RequiredReviews-a.CompletedReviews)
	}
	return nil
}

type ResponseAction struct {
	ID        string    `json:"id"`
	AnomalyID string    `json:"anomaly_id"`
	ActorID   string    `json:"actor_id"`
	Kind      string    `json:"kind"`
	Result    string    `json:"result"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
}
