package domain

import "time"

type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobClaimed   JobStatus = "claimed"
	JobCompleted JobStatus = "completed"
	JobFailed    JobStatus = "failed"
)

type BackgroundJob struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	ObjectID    string     `json:"object_id"`
	Status      JobStatus  `json:"status"`
	Owner       string     `json:"owner"`
	LeaseUntil  *time.Time `json:"lease_until,omitempty"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"last_error,omitempty"`
	AvailableAt time.Time  `json:"available_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}
