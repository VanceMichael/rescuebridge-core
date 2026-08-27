package domain

import (
	"fmt"
	"strings"
	"time"
)

type FieldReport struct {
	ID         int64     `json:"id"`
	MissionID  int64     `json:"mission_id"`
	AuthorID   int64     `json:"author_id"`
	Kind       string    `json:"kind"`
	Summary    string    `json:"summary"`
	SignalKbps int64     `json:"signal_kbps"`
	ObservedAt time.Time `json:"observed_at"`
	CreatedAt  time.Time `json:"created_at"`
}

func (r FieldReport) Validate(now time.Time) error {
	if r.MissionID <= 0 || r.AuthorID <= 0 || len(strings.TrimSpace(r.Summary)) < 8 || r.SignalKbps < 0 {
		return fmt.Errorf("field report: %w", ErrInvalid)
	}
	switch r.Kind {
	case "arrival", "progress", "restoration", "safety":
	default:
		return fmt.Errorf("report kind: %w", ErrInvalid)
	}
	if r.ObservedAt.After(now.Add(5*time.Minute)) || r.ObservedAt.Before(now.Add(-30*24*time.Hour)) {
		return fmt.Errorf("observation time outside accepted boundary: %w", ErrInvalid)
	}
	return nil
}
