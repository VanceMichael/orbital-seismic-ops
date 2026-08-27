package domain

import "time"

type Role string

const (
	RoleOperator   Role = "operator"
	RoleEngineer   Role = "engineer"
	RoleResearcher Role = "researcher"
	RoleAuditor    Role = "auditor"
)

type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         Role      `json:"role"`
	SiteID       string    `json:"site_id"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
}

type Session struct {
	ID        string     `json:"id"`
	UserID    string     `json:"user_id"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (s Session) Valid(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

func (r Role) CanOperate() bool   { return r == RoleOperator || r == RoleEngineer }
func (r Role) CanCalibrate() bool { return r == RoleEngineer }
func (r Role) CanResearch() bool  { return r == RoleResearcher || r == RoleEngineer }
func (r Role) CanAudit() bool     { return r == RoleAuditor }
