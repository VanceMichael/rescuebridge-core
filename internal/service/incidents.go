package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/idempotency"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
)

type IncidentService struct {
	store *store.Store
	clock clock.Clock
}

type CreateIncidentInput struct {
	Code        string          `json:"code"`
	Title       string          `json:"title"`
	Region      string          `json:"region"`
	Description string          `json:"description"`
	Severity    domain.Severity `json:"severity"`
}

type TransitionIncidentInput struct {
	Status  domain.IncidentStatus `json:"status"`
	Version int64                 `json:"version"`
}

func NewIncidentService(data *store.Store, businessClock clock.Clock) *IncidentService {
	return &IncidentService{store: data, clock: businessClock}
}

func (s *IncidentService) Create(ctx context.Context, principal domain.Principal, input CreateIncidentInput, key string) (domain.Incident, bool, error) {
	if err := principal.Require(domain.RoleCoordinator); err != nil {
		return domain.Incident{}, false, err
	}
	scope := idempotency.Scope{ActorID: principal.UserID, Method: "POST", Path: "/v1/incidents", Key: key}
	if err := scope.Validate(); err != nil {
		return domain.Incident{}, false, fmt.Errorf("idempotency: %w", domain.ErrInvalid)
	}
	requestHash, err := idempotency.RequestHash(input)
	if err != nil {
		return domain.Incident{}, false, err
	}
	now := s.clock.Now()
	incident, err := domain.NewIncident(input.Code, input.Title, input.Region, input.Description, input.Severity, principal.UserID, now)
	if err != nil {
		return domain.Incident{}, false, err
	}
	var replayed bool
	err = s.store.WithTx(ctx, func(tx *store.Tx) error {
		record, found, err := tx.FindIdempotency(ctx, scope, now)
		if err != nil {
			return err
		}
		if found {
			if err := store.VerifyIdempotency(record, requestHash); err != nil {
				return err
			}
			if err := json.Unmarshal(record.Response, &incident); err != nil {
				return fmt.Errorf("decode saved incident response: %w", err)
			}
			replayed = true
			return nil
		}
		incident, err = tx.CreateIncident(ctx, incident)
		if err != nil {
			return err
		}
		event, _ := store.NewAudit(principal.UserID, "incident", incident.ID, "incident.declare", "success", RequestID(ctx), map[string]any{"severity": incident.Severity, "region": incident.Region}, now)
		if err := tx.Audit(ctx, event); err != nil {
			return err
		}
		if _, err := tx.EnqueueJob(ctx, "incident_snapshot", fmt.Sprintf("incident-snapshot:%d:v%d", incident.ID, incident.Version), map[string]any{"incident_id": incident.ID}, now, 5); err != nil {
			return err
		}
		return tx.SaveIdempotency(ctx, scope, requestHash, 201, incident, now, now.Add(24*time.Hour))
	})
	return incident, replayed, err
}

func (s *IncidentService) Transition(ctx context.Context, principal domain.Principal, id int64, input TransitionIncidentInput) (domain.Incident, error) {
	if err := principal.Require(domain.RoleCoordinator); err != nil {
		return domain.Incident{}, err
	}
	now := s.clock.Now()
	var result domain.Incident
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		current, err := tx.Incident(ctx, id)
		if err != nil {
			return err
		}
		if current.Version != input.Version {
			return fmt.Errorf("incident changed since read: %w", domain.ErrVersion)
		}
		if input.Status == domain.IncidentResolved {
			open, err := tx.CountOpenMissions(ctx, id)
			if err != nil {
				return err
			}
			if open > 0 {
				return fmt.Errorf("%d missions remain open: %w", open, domain.ErrConflict)
			}
		}
		expectedVersion := current.Version
		if err := current.Transition(input.Status, now); err != nil {
			return err
		}
		if err := tx.UpdateIncidentState(ctx, current, expectedVersion); err != nil {
			return err
		}
		event, _ := store.NewAudit(principal.UserID, "incident", current.ID, "incident.transition", "success", RequestID(ctx), map[string]any{"from_version": expectedVersion, "status": current.Status}, now)
		if err := tx.Audit(ctx, event); err != nil {
			return err
		}
		result = current
		return nil
	})
	return result, err
}

func (s *IncidentService) Get(ctx context.Context, principal domain.Principal, id int64) (domain.Incident, error) {
	if err := principal.Require(domain.RoleCoordinator, domain.RoleFieldLead, domain.RoleAuditor); err != nil {
		return domain.Incident{}, err
	}
	return s.store.Incident(ctx, id)
}

func (s *IncidentService) List(ctx context.Context, principal domain.Principal, filter store.IncidentFilter) (store.IncidentPage, error) {
	if err := principal.Require(domain.RoleCoordinator, domain.RoleFieldLead, domain.RoleAuditor); err != nil {
		return store.IncidentPage{}, err
	}
	return s.store.ListIncidents(ctx, filter)
}

var _ = errors.Is
