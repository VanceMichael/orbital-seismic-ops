package domain

import (
	"fmt"
	"time"
)

type StationStatus string

const (
	StationOffline     StationStatus = "offline"
	StationCalibrating StationStatus = "calibrating"
	StationReady       StationStatus = "ready"
	StationSuspended   StationStatus = "suspended"
)

type SensorStation struct {
	ID             string        `json:"id"`
	SiteID         string        `json:"site_id"`
	Code           string        `json:"code"`
	Status         StationStatus `json:"status"`
	Capabilities   []string      `json:"capabilities"`
	CalibrationDue time.Time     `json:"calibration_due"`
	Version        int64         `json:"version"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

func (s SensorStation) Eligible(now time.Time, capability string) error {
	if s.Status != StationReady {
		return fmt.Errorf("%w: station %s is not ready", ErrInvalidTransition, s.Code)
	}
	if !now.Before(s.CalibrationDue) {
		return fmt.Errorf("%w: station %s calibration expired", ErrExpired, s.Code)
	}
	for _, value := range s.Capabilities {
		if value == capability {
			return nil
		}
	}
	return fmt.Errorf("%w: station %s lacks %s", ErrValidation, s.Code, capability)
}

type CalibrationStatus string

const (
	CalibrationPending CalibrationStatus = "pending"
	CalibrationRunning CalibrationStatus = "running"
	CalibrationPassed  CalibrationStatus = "passed"
	CalibrationFailed  CalibrationStatus = "failed"
)

type CalibrationRun struct {
	ID             string            `json:"id"`
	StationID      string            `json:"station_id"`
	StationVersion int64             `json:"station_version"`
	Status         CalibrationStatus `json:"status"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	FinishedAt     *time.Time        `json:"finished_at,omitempty"`
	Report         string            `json:"report,omitempty"`
	CreatedBy      string            `json:"created_by"`
	CreatedAt      time.Time         `json:"created_at"`
}
