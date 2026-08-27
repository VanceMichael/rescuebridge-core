package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobDead      JobStatus = "dead"
)

type Job struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	Status      JobStatus       `json:"status"`
	Attempts    int             `json:"attempts"`
	MaxAttempts int             `json:"max_attempts"`
	AvailableAt time.Time       `json:"available_at"`
	LeaseOwner  string          `json:"lease_owner,omitempty"`
	LeaseUntil  *time.Time      `json:"lease_until,omitempty"`
	LastError   string          `json:"last_error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func (j Job) Validate() error {
	if strings.TrimSpace(j.Kind) == "" || !json.Valid(j.Payload) {
		return fmt.Errorf("%w: job kind or payload", ErrInvalid)
	}
	if j.MaxAttempts < 1 || j.MaxAttempts > 20 || j.Attempts < 0 || j.Attempts > j.MaxAttempts {
		return fmt.Errorf("%w: job attempts", ErrInvalid)
	}
	switch j.Status {
	case JobPending, JobRunning, JobSucceeded, JobDead:
		return nil
	default:
		return fmt.Errorf("%w: job status %q", ErrInvalid, j.Status)
	}
}

func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 8 {
		attempt = 8
	}
	return time.Duration(1<<(attempt-1)) * time.Second
}

type Page struct {
	Limit  int
	Offset int
	Sort   string
	Desc   bool
}

func (p Page) Normalize(allowed map[string]struct{}, defaultSort string) (Page, error) {
	if p.Limit == 0 {
		p.Limit = 25
	}
	if p.Limit < 1 || p.Limit > 100 || p.Offset < 0 {
		return Page{}, fmt.Errorf("%w: page bounds", ErrInvalid)
	}
	if p.Sort == "" {
		p.Sort = defaultSort
	}
	if _, ok := allowed[p.Sort]; !ok {
		return Page{}, fmt.Errorf("%w: sort field %q", ErrInvalid, p.Sort)
	}
	return p, nil
}
