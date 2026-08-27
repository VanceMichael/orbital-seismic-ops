package domain

import (
	"fmt"
	"time"
)

type CampaignStatus string

const (
	CampaignDraft     CampaignStatus = "draft"
	CampaignApproved  CampaignStatus = "approved"
	CampaignActive    CampaignStatus = "active"
	CampaignCompleted CampaignStatus = "completed"
	CampaignCancelled CampaignStatus = "cancelled"
)

type LaunchCampaign struct {
	ID        string         `json:"id"`
	SiteID    string         `json:"site_id"`
	Name      string         `json:"name"`
	Status    CampaignStatus `json:"status"`
	StartsAt  time.Time      `json:"starts_at"`
	EndsAt    time.Time      `json:"ends_at"`
	Version   int64          `json:"version"`
	CreatedBy string         `json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

func (c LaunchCampaign) Validate() error {
	if c.SiteID == "" || c.Name == "" || c.CreatedBy == "" {
		return fmt.Errorf("%w: campaign identity fields are required", ErrValidation)
	}
	if !c.StartsAt.Before(c.EndsAt) {
		return fmt.Errorf("%w: campaign end must follow start", ErrValidation)
	}
	return nil
}

func (c *LaunchCampaign) Transition(next CampaignStatus) error {
	allowed := map[CampaignStatus]map[CampaignStatus]bool{
		CampaignDraft:    {CampaignApproved: true, CampaignCancelled: true},
		CampaignApproved: {CampaignActive: true, CampaignCancelled: true},
		CampaignActive:   {CampaignCompleted: true, CampaignCancelled: true},
	}
	if !allowed[c.Status][next] {
		return fmt.Errorf("%w: campaign %s to %s", ErrInvalidTransition, c.Status, next)
	}
	c.Status = next
	c.Version++
	return nil
}

type WindowStatus string

const (
	WindowPlanned   WindowStatus = "planned"
	WindowArmed     WindowStatus = "armed"
	WindowRunning   WindowStatus = "running"
	WindowClosed    WindowStatus = "closed"
	WindowCancelled WindowStatus = "cancelled"
)

type LaunchWindow struct {
	ID         string       `json:"id"`
	CampaignID string       `json:"campaign_id"`
	PadCode    string       `json:"pad_code"`
	StartsAt   time.Time    `json:"starts_at"`
	EndsAt     time.Time    `json:"ends_at"`
	Status     WindowStatus `json:"status"`
	Version    int64        `json:"version"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
}

func (w LaunchWindow) Validate(campaign LaunchCampaign) error {
	if w.CampaignID != campaign.ID || w.PadCode == "" {
		return fmt.Errorf("%w: window does not belong to campaign", ErrValidation)
	}
	if w.StartsAt.Before(campaign.StartsAt) || w.EndsAt.After(campaign.EndsAt) || !w.StartsAt.Before(w.EndsAt) {
		return fmt.Errorf("%w: window outside campaign interval", ErrValidation)
	}
	if campaign.Status != CampaignApproved && campaign.Status != CampaignActive {
		return fmt.Errorf("%w: campaign is not schedulable", ErrInvalidTransition)
	}
	return nil
}
