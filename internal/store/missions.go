package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

func (tx *Tx) CreateMission(ctx context.Context, mission domain.Mission) (domain.Mission, error) {
	result, err := tx.tx.ExecContext(ctx, `INSERT INTO missions(incident_id,team_id,site_id,objective,priority,starts_at,ends_at,status,version,created_by,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, mission.IncidentID, mission.TeamID, mission.SiteID, mission.Objective, mission.Priority,
		mission.StartsAt.Format(time.RFC3339Nano), mission.EndsAt.Format(time.RFC3339Nano), mission.Status, mission.Version, mission.CreatedBy,
		mission.CreatedAt.Format(time.RFC3339Nano), mission.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return domain.Mission{}, fmt.Errorf("create mission: %w", classify(err))
	}
	mission.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Mission{}, fmt.Errorf("read mission id: %w", err)
	}
	return mission, nil
}

func (s *Store) Mission(ctx context.Context, id int64) (domain.Mission, error) {
	return missionByID(ctx, s.db, id)
}
func (tx *Tx) Mission(ctx context.Context, id int64) (domain.Mission, error) {
	return missionByID(ctx, tx.tx, id)
}

func missionByID(ctx context.Context, q querier, id int64) (domain.Mission, error) {
	var mission domain.Mission
	var startsAt, endsAt, createdAt, updatedAt string
	var acceptedAt, arrivedAt, completedAt sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id,incident_id,team_id,site_id,objective,priority,starts_at,ends_at,status,version,created_by,accepted_at,arrived_at,completed_at,created_at,updated_at FROM missions WHERE id=?`, id).
		Scan(&mission.ID, &mission.IncidentID, &mission.TeamID, &mission.SiteID, &mission.Objective, &mission.Priority, &startsAt, &endsAt,
			&mission.Status, &mission.Version, &mission.CreatedBy, &acceptedAt, &arrivedAt, &completedAt, &createdAt, &updatedAt)
	if err != nil {
		return domain.Mission{}, fmt.Errorf("find mission: %w", classify(err))
	}
	mission.StartsAt, _ = time.Parse(time.RFC3339Nano, startsAt)
	mission.EndsAt, _ = time.Parse(time.RFC3339Nano, endsAt)
	mission.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	mission.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	mission.AcceptedAt = scanNullableTime(acceptedAt)
	mission.ArrivedAt = scanNullableTime(arrivedAt)
	mission.CompletedAt = scanNullableTime(completedAt)
	return mission, nil
}

func (tx *Tx) UpdateMission(ctx context.Context, mission domain.Mission, expectedVersion int64) error {
	result, err := tx.tx.ExecContext(ctx, `UPDATE missions SET status=?,version=?,accepted_at=?,arrived_at=?,completed_at=?,updated_at=? WHERE id=? AND version=?`,
		mission.Status, mission.Version, nullableTimeString(mission.AcceptedAt), nullableTimeString(mission.ArrivedAt), nullableTimeString(mission.CompletedAt),
		mission.UpdatedAt.Format(time.RFC3339Nano), mission.ID, expectedVersion)
	if err != nil {
		return fmt.Errorf("update mission: %w", classify(err))
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("mission %d version %d: %w", mission.ID, expectedVersion, domain.ErrVersion)
	}
	return nil
}

func nullableTimeString(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func (tx *Tx) CreateReport(ctx context.Context, report domain.FieldReport) (domain.FieldReport, error) {
	result, err := tx.tx.ExecContext(ctx, `INSERT INTO field_reports(mission_id,author_id,kind,summary,signal_kbps,observed_at,created_at) VALUES(?,?,?,?,?,?,?)`,
		report.MissionID, report.AuthorID, report.Kind, report.Summary, report.SignalKbps, report.ObservedAt.Format(time.RFC3339Nano), report.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return domain.FieldReport{}, fmt.Errorf("create field report: %w", classify(err))
	}
	report.ID, err = result.LastInsertId()
	if err != nil {
		return domain.FieldReport{}, fmt.Errorf("read report id: %w", err)
	}
	return report, nil
}

func (s *Store) ListMissionReports(ctx context.Context, missionID int64) ([]domain.FieldReport, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,mission_id,author_id,kind,summary,signal_kbps,observed_at,created_at FROM field_reports WHERE mission_id=? ORDER BY observed_at,id`, missionID)
	if err != nil {
		return nil, fmt.Errorf("list reports: %w", classify(err))
	}
	defer rows.Close()
	reports := make([]domain.FieldReport, 0)
	for rows.Next() {
		var report domain.FieldReport
		var observedAt, createdAt string
		if err := rows.Scan(&report.ID, &report.MissionID, &report.AuthorID, &report.Kind, &report.Summary, &report.SignalKbps, &observedAt, &createdAt); err != nil {
			return nil, fmt.Errorf("scan report: %w", err)
		}
		report.ObservedAt, _ = time.Parse(time.RFC3339Nano, observedAt)
		report.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		reports = append(reports, report)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.cacheMissionReports(missionID, reports)
	return cloneMissionReports(reports), nil
}

func (s *Store) CachedMissionReports(missionID int64) ([]domain.FieldReport, bool) {
	s.reportCacheMu.RLock()
	reports, ok := s.reportCache[missionID]
	s.reportCacheMu.RUnlock()
	if !ok {
		return nil, false
	}
	return cloneMissionReports(reports), true
}

func (s *Store) cacheMissionReports(missionID int64, reports []domain.FieldReport) {
	s.reportCacheMu.Lock()
	s.reportCache[missionID] = cloneMissionReports(reports)
	s.reportCacheMu.Unlock()
}

func cloneMissionReports(reports []domain.FieldReport) []domain.FieldReport {
	if reports == nil {
		return nil
	}
	cloned := make([]domain.FieldReport, len(reports))
	copy(cloned, reports)
	return cloned
}
