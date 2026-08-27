package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/idempotency"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
)

type MissionService struct {
	store *store.Store
	clock clock.Clock
}

type CreateMissionInput struct {
	IncidentID int64     `json:"incident_id"`
	TeamID     int64     `json:"team_id"`
	SiteID     int64     `json:"site_id"`
	Objective  string    `json:"objective"`
	Priority   int       `json:"priority"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
}

type AdvanceMissionInput struct {
	Status  domain.MissionStatus `json:"status"`
	Version int64                `json:"version"`
	Report  *ReportInput         `json:"report,omitempty"`
}

type ReportInput struct {
	Kind       string    `json:"kind"`
	Summary    string    `json:"summary"`
	SignalKbps int64     `json:"signal_kbps"`
	ObservedAt time.Time `json:"observed_at"`
}

func NewMissionService(data *store.Store, businessClock clock.Clock) *MissionService {
	return &MissionService{store: data, clock: businessClock}
}

func (s *MissionService) Create(ctx context.Context, principal domain.Principal, input CreateMissionInput, key string) (domain.Mission, bool, error) {
	if err := principal.Require(domain.RoleCoordinator); err != nil {
		return domain.Mission{}, false, err
	}
	scope := idempotency.Scope{ActorID: principal.UserID, Method: "POST", Path: "/v1/missions", Key: key}
	if err := scope.Validate(); err != nil {
		return domain.Mission{}, false, fmt.Errorf("idempotency: %w", domain.ErrInvalid)
	}
	requestHash, err := idempotency.RequestHash(input)
	if err != nil {
		return domain.Mission{}, false, err
	}
	now := s.clock.Now()
	mission, err := domain.NewMission(input.IncidentID, input.TeamID, input.SiteID, principal.UserID, input.Objective, input.Priority, input.StartsAt, input.EndsAt, now)
	if err != nil {
		return domain.Mission{}, false, err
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
			if err := json.Unmarshal(record.Response, &mission); err != nil {
				return fmt.Errorf("decode saved mission response: %w", err)
			}
			replayed = true
			return nil
		}
		incident, err := tx.Incident(ctx, input.IncidentID)
		if err != nil {
			return err
		}
		if incident.Status != domain.IncidentActive && incident.Status != domain.IncidentStabilizing {
			return fmt.Errorf("incident %s cannot receive missions: %w", incident.Status, domain.ErrConflict)
		}
		team, err := tx.Team(ctx, input.TeamID)
		if err != nil {
			return err
		}
		if !team.Active {
			return fmt.Errorf("team inactive: %w", domain.ErrConflict)
		}
		site, err := tx.Site(ctx, input.SiteID)
		if err != nil {
			return err
		}
		if site.IncidentID != incident.ID {
			return fmt.Errorf("site outside incident: %w", domain.ErrForbidden)
		}
		if overlap, err := tx.OverlappingReservations(ctx, team.ID, mission.StartsAt, mission.EndsAt); err != nil {
			return err
		} else if overlap > 0 {
			return fmt.Errorf("team has overlapping mission: %w", domain.ErrConflict)
		}
		mission, err = tx.CreateMission(ctx, mission)
		if err != nil {
			return err
		}
		if err := tx.Reserve(ctx, mission, now); err != nil {
			return err
		}
		event, _ := store.NewAudit(principal.UserID, "mission", mission.ID, "mission.plan", "success", RequestID(ctx), map[string]any{"incident_id": mission.IncidentID, "team_id": mission.TeamID, "site_id": mission.SiteID}, now)
		if err := tx.Audit(ctx, event); err != nil {
			return err
		}
		if _, err := tx.EnqueueJob(ctx, "mission_reminder", fmt.Sprintf("mission-reminder:%d", mission.ID), map[string]any{"mission_id": mission.ID}, mission.StartsAt.Add(-15*time.Minute), 6); err != nil {
			return err
		}
		return tx.SaveIdempotency(ctx, scope, requestHash, 201, mission, now, now.Add(24*time.Hour))
	})
	return mission, replayed, err
}

func (s *MissionService) Advance(ctx context.Context, principal domain.Principal, id int64, input AdvanceMissionInput) (domain.Mission, error) {
	now := s.clock.Now()
	var result domain.Mission
	var event store.AuditEvent
	var restoration *store.MissionRestorationJob
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		mission, err := tx.Mission(ctx, id)
		if err != nil {
			return err
		}
		if mission.Version != input.Version {
			return fmt.Errorf("mission changed since read: %w", domain.ErrVersion)
		}
		if principal.Role == domain.RoleFieldLead {
			if principal.TeamID == nil || *principal.TeamID != mission.TeamID {
				return fmt.Errorf("mission belongs to another team: %w", domain.ErrForbidden)
			}
			if input.Status == domain.MissionCancelled {
				return fmt.Errorf("field lead cannot cancel: %w", domain.ErrForbidden)
			}
		} else if err := principal.Require(domain.RoleCoordinator); err != nil {
			return err
		}
		expectedVersion := mission.Version
		if err := mission.Transition(input.Status, now); err != nil {
			return err
		}
		if input.Status == domain.MissionOnsite || input.Status == domain.MissionCompleted {
			if input.Report == nil {
				return fmt.Errorf("state requires field report: %w", domain.ErrInvalid)
			}
			report := domain.FieldReport{MissionID: mission.ID, AuthorID: principal.UserID, Kind: input.Report.Kind, Summary: input.Report.Summary, SignalKbps: input.Report.SignalKbps, ObservedAt: input.Report.ObservedAt, CreatedAt: now}
			if err := report.Validate(now); err != nil {
				return err
			}
			if _, err := tx.CreateReport(ctx, report); err != nil {
				return err
			}
		}
		if err := tx.UpdateMission(ctx, mission, expectedVersion); err != nil {
			return err
		}
		if input.Status == domain.MissionCompleted || input.Status == domain.MissionCancelled {
			if err := tx.ReleaseReservation(ctx, mission.ID, string(input.Status), now); err != nil {
				return err
			}
		}
		event, _ = store.NewAudit(principal.UserID, "mission", mission.ID, "mission.advance", "success", RequestID(ctx), map[string]any{"status": mission.Status, "version": mission.Version}, now)
		if input.Status == domain.MissionCompleted {
			restoration = &store.MissionRestorationJob{
				DedupeKey:   fmt.Sprintf("site-review:%d:v%d", mission.SiteID, mission.Version),
				Payload:     map[string]any{"mission_id": mission.ID, "site_id": mission.SiteID},
				AvailableAt: now,
				MaxAttempts: 5,
			}
		}
		result = mission
		return nil
	})
	if err == nil {
		err = s.store.PersistMissionAdvanceEffects(ctx, event, restoration)
	}
	return result, err
}

func (s *MissionService) Get(ctx context.Context, principal domain.Principal, id int64) (domain.Mission, error) {
	mission, err := s.store.Mission(ctx, id)
	if err != nil {
		return domain.Mission{}, err
	}
	if principal.Role == domain.RoleFieldLead && (principal.TeamID == nil || *principal.TeamID != mission.TeamID) {
		return domain.Mission{}, fmt.Errorf("mission belongs to another team: %w", domain.ErrForbidden)
	}
	if err := principal.Require(domain.RoleCoordinator, domain.RoleFieldLead, domain.RoleAuditor); err != nil {
		return domain.Mission{}, err
	}
	return mission, nil
}

func (s *MissionService) Reports(ctx context.Context, principal domain.Principal, missionID int64) ([]domain.FieldReport, error) {
	if _, err := s.Get(ctx, principal, missionID); err != nil {
		return nil, err
	}
	return s.store.ListMissionReports(ctx, missionID)
}
