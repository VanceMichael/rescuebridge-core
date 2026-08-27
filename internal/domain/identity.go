package domain

import (
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	RoleCoordinator Role = "coordinator"
	RoleFieldLead   Role = "field_lead"
	RoleAuditor     Role = "auditor"
)

func (r Role) Valid() bool {
	switch r {
	case RoleCoordinator, RoleFieldLead, RoleAuditor:
		return true
	default:
		return false
	}
}

type User struct {
	ID           int64     `json:"id"`
	Email        string    `json:"email"`
	DisplayName  string    `json:"display_name"`
	Role         Role      `json:"role"`
	TeamID       *int64    `json:"team_id,omitempty"`
	PasswordHash string    `json:"-"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
}

func (u User) Validate() error {
	if u.ID < 0 || !strings.Contains(u.Email, "@") || strings.TrimSpace(u.DisplayName) == "" || !u.Role.Valid() {
		return fmt.Errorf("user: %w", ErrInvalid)
	}
	if u.Role == RoleFieldLead && u.TeamID == nil {
		return fmt.Errorf("field lead requires team: %w", ErrInvalid)
	}
	return nil
}

type Session struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (s Session) Usable(at time.Time) error {
	if s.RevokedAt != nil {
		return fmt.Errorf("session revoked: %w", ErrUnauthorized)
	}
	if !at.Before(s.ExpiresAt) {
		return fmt.Errorf("session expired: %w", ErrExpired)
	}
	return nil
}

type Principal struct {
	UserID  int64
	Role    Role
	TeamID  *int64
	Session int64
}

func (p Principal) Require(roles ...Role) error {
	for _, role := range roles {
		if p.Role == role {
			return nil
		}
	}
	return fmt.Errorf("role %s: %w", p.Role, ErrForbidden)
}
