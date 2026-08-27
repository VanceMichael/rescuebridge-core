package domain

import (
	"fmt"
	"strings"
	"time"
)

type IncidentStatus string

const (
	IncidentDeclared    IncidentStatus = "declared"
	IncidentActive      IncidentStatus = "active"
	IncidentStabilizing IncidentStatus = "stabilizing"
	IncidentResolved    IncidentStatus = "resolved"
)

type Severity string

const (
	SeverityModerate Severity = "moderate"
	SeverityMajor    Severity = "major"
	SeverityCritical Severity = "critical"
)

type Incident struct {
	ID          int64          `json:"id"`
	Code        string         `json:"code"`
	Title       string         `json:"title"`
	Region      string         `json:"region"`
	Description string         `json:"description"`
	Severity    Severity       `json:"severity"`
	Status      IncidentStatus `json:"status"`
	Version     int64          `json:"version"`
	DeclaredBy  int64          `json:"declared_by"`
	DeclaredAt  time.Time      `json:"declared_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

func NewIncident(code, title, region, description string, severity Severity, actor int64, now time.Time) (Incident, error) {
	i := Incident{Code: strings.TrimSpace(code), Title: strings.TrimSpace(title), Region: strings.TrimSpace(region), Description: strings.TrimSpace(description), Severity: severity, Status: IncidentDeclared, Version: 1, DeclaredBy: actor, DeclaredAt: now.UTC(), UpdatedAt: now.UTC()}
	if err := i.Validate(); err != nil {
		return Incident{}, err
	}
	return i, nil
}

func (i Incident) Validate() error {
	if len(i.Code) < 4 || len(i.Code) > 32 || len(i.Title) < 4 || i.Region == "" || i.DeclaredBy <= 0 {
		return fmt.Errorf("incident fields: %w", ErrInvalid)
	}
	switch i.Severity {
	case SeverityModerate, SeverityMajor, SeverityCritical:
	default:
		return fmt.Errorf("severity %q: %w", i.Severity, ErrInvalid)
	}
	return nil
}

func (i *Incident) Transition(next IncidentStatus, now time.Time) error {
	allowed := map[IncidentStatus]map[IncidentStatus]bool{
		IncidentDeclared:    {IncidentActive: true},
		IncidentActive:      {IncidentStabilizing: true},
		IncidentStabilizing: {IncidentActive: true, IncidentResolved: true},
	}
	if !allowed[i.Status][next] {
		return fmt.Errorf("incident %s to %s: %w", i.Status, next, ErrIllegalState)
	}
	i.Status = next
	i.Version++
	i.UpdatedAt = now.UTC()
	return nil
}
