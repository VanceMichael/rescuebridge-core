package domain

import (
	"fmt"
	"strings"
	"time"
)

type MissionStatus string

const (
	MissionPlanned   MissionStatus = "planned"
	MissionAccepted  MissionStatus = "accepted"
	MissionOnsite    MissionStatus = "onsite"
	MissionCompleted MissionStatus = "completed"
	MissionCancelled MissionStatus = "cancelled"
)

type Mission struct {
	ID          int64         `json:"id"`
	IncidentID  int64         `json:"incident_id"`
	TeamID      int64         `json:"team_id"`
	SiteID      int64         `json:"site_id"`
	Objective   string        `json:"objective"`
	Priority    int           `json:"priority"`
	StartsAt    time.Time     `json:"starts_at"`
	EndsAt      time.Time     `json:"ends_at"`
	Status      MissionStatus `json:"status"`
	Version     int64         `json:"version"`
	CreatedBy   int64         `json:"created_by"`
	AcceptedAt  *time.Time    `json:"accepted_at,omitempty"`
	ArrivedAt   *time.Time    `json:"arrived_at,omitempty"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

func NewMission(incidentID, teamID, siteID, actor int64, objective string, priority int, startsAt, endsAt, now time.Time) (Mission, error) {
	m := Mission{IncidentID: incidentID, TeamID: teamID, SiteID: siteID, Objective: strings.TrimSpace(objective), Priority: priority, StartsAt: startsAt.UTC(), EndsAt: endsAt.UTC(), Status: MissionPlanned, Version: 1, CreatedBy: actor, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	if err := m.Validate(); err != nil {
		return Mission{}, err
	}
	return m, nil
}

func (m Mission) Validate() error {
	if m.IncidentID <= 0 || m.TeamID <= 0 || m.SiteID <= 0 || m.CreatedBy <= 0 || len(m.Objective) < 8 {
		return fmt.Errorf("mission fields: %w", ErrInvalid)
	}
	if m.Priority < 1 || m.Priority > 5 || !m.StartsAt.Before(m.EndsAt) {
		return fmt.Errorf("mission window or priority: %w", ErrInvalid)
	}
	if m.EndsAt.Sub(m.StartsAt) > 14*24*time.Hour {
		return fmt.Errorf("mission window too long: %w", ErrInvalid)
	}
	return nil
}

func (m *Mission) Transition(next MissionStatus, now time.Time) error {
	allowed := map[MissionStatus]map[MissionStatus]bool{
		MissionPlanned:  {MissionAccepted: true, MissionCancelled: true},
		MissionAccepted: {MissionOnsite: true, MissionCancelled: true},
		MissionOnsite:   {MissionCompleted: true},
	}
	if !allowed[m.Status][next] {
		return fmt.Errorf("mission %s to %s: %w", m.Status, next, ErrIllegalState)
	}
	stamp := now.UTC()
	switch next {
	case MissionAccepted:
		m.AcceptedAt = &stamp
	case MissionOnsite:
		m.ArrivedAt = &stamp
	case MissionCompleted:
		m.CompletedAt = &stamp
	}
	m.Status = next
	m.Version++
	m.UpdatedAt = stamp
	return nil
}

func WindowsOverlap(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && bStart.Before(aEnd)
}
