package domain

import (
	"fmt"
	"strings"
	"time"
)

type SiteStatus string

const (
	SiteOperational SiteStatus = "operational"
	SiteDegraded    SiteStatus = "degraded"
	SiteOffline     SiteStatus = "offline"
	SiteRecovering  SiteStatus = "recovering"
)

type Site struct {
	ID           int64      `json:"id"`
	IncidentID   int64      `json:"incident_id"`
	Code         string     `json:"code"`
	Name         string     `json:"name"`
	Address      string     `json:"address"`
	Latitude     float64    `json:"latitude"`
	Longitude    float64    `json:"longitude"`
	Priority     int        `json:"priority"`
	Status       SiteStatus `json:"status"`
	CapacityKbps int64      `json:"capacity_kbps"`
	Version      int64      `json:"version"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (s Site) Validate() error {
	if s.IncidentID <= 0 || strings.TrimSpace(s.Code) == "" || strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("%w: site identity", ErrInvalid)
	}
	if s.Latitude < -90 || s.Latitude > 90 || s.Longitude < -180 || s.Longitude > 180 {
		return fmt.Errorf("%w: coordinates", ErrInvalid)
	}
	if s.Priority < 1 || s.Priority > 5 || s.CapacityKbps < 0 {
		return fmt.Errorf("%w: priority or capacity", ErrInvalid)
	}
	switch s.Status {
	case SiteOperational, SiteDegraded, SiteOffline, SiteRecovering:
		return nil
	default:
		return fmt.Errorf("%w: site status %q", ErrInvalid, s.Status)
	}
}

func (s SiteStatus) CanTransition(next SiteStatus) bool {
	switch s {
	case SiteOperational:
		return next == SiteDegraded || next == SiteOffline
	case SiteDegraded:
		return next == SiteOffline || next == SiteRecovering || next == SiteOperational
	case SiteOffline:
		return next == SiteRecovering
	case SiteRecovering:
		return next == SiteOperational || next == SiteDegraded || next == SiteOffline
	default:
		return false
	}
}

type Team struct {
	ID           int64     `json:"id"`
	Code         string    `json:"code"`
	Name         string    `json:"name"`
	Region       string    `json:"region"`
	Capabilities []string  `json:"capabilities"`
	Active       bool      `json:"active"`
	Version      int64     `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (t Team) Validate() error {
	if strings.TrimSpace(t.Code) == "" || strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Region) == "" {
		return fmt.Errorf("%w: team identity", ErrInvalid)
	}
	if len(t.Capabilities) == 0 {
		return fmt.Errorf("%w: team capabilities", ErrInvalid)
	}
	for _, capability := range t.Capabilities {
		if strings.TrimSpace(capability) == "" {
			return fmt.Errorf("%w: blank team capability", ErrInvalid)
		}
	}
	return nil
}
