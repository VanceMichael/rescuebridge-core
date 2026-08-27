package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

type IncidentFilter struct {
	Status domain.IncidentStatus
	Region string
	Search string
	Page   domain.Page
}

type IncidentPage struct {
	Items  []domain.Incident `json:"items"`
	Total  int               `json:"total"`
	Limit  int               `json:"limit"`
	Offset int               `json:"offset"`
}

func (s *Store) CreateIncident(ctx context.Context, incident domain.Incident) (domain.Incident, error) {
	return createIncident(ctx, s.db, incident)
}

func (tx *Tx) CreateIncident(ctx context.Context, incident domain.Incident) (domain.Incident, error) {
	return createIncident(ctx, tx.tx, incident)
}

func createIncident(ctx context.Context, q querier, incident domain.Incident) (domain.Incident, error) {
	result, err := q.ExecContext(ctx, `INSERT INTO incidents(code,title,region,description,severity,status,version,declared_by,declared_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, incident.Code, incident.Title, incident.Region, incident.Description, incident.Severity,
		incident.Status, incident.Version, incident.DeclaredBy, incident.DeclaredAt.Format(time.RFC3339Nano), incident.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return domain.Incident{}, fmt.Errorf("create incident: %w", classify(err))
	}
	incident.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Incident{}, fmt.Errorf("read incident id: %w", err)
	}
	return incident, nil
}

func (s *Store) Incident(ctx context.Context, id int64) (domain.Incident, error) {
	return incidentByID(ctx, s.db, id)
}

func (tx *Tx) Incident(ctx context.Context, id int64) (domain.Incident, error) {
	return incidentByID(ctx, tx.tx, id)
}

func incidentByID(ctx context.Context, q querier, id int64) (domain.Incident, error) {
	row := q.QueryRowContext(ctx, `SELECT id,code,title,region,description,severity,status,version,declared_by,declared_at,updated_at FROM incidents WHERE id=?`, id)
	return scanIncident(row)
}

func scanIncident(row *sql.Row) (domain.Incident, error) {
	var incident domain.Incident
	var declared, updated string
	if err := row.Scan(&incident.ID, &incident.Code, &incident.Title, &incident.Region, &incident.Description, &incident.Severity,
		&incident.Status, &incident.Version, &incident.DeclaredBy, &declared, &updated); err != nil {
		return domain.Incident{}, fmt.Errorf("scan incident: %w", classify(err))
	}
	var err error
	if incident.DeclaredAt, err = time.Parse(time.RFC3339Nano, declared); err != nil {
		return domain.Incident{}, fmt.Errorf("parse incident declared time: %w", err)
	}
	if incident.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return domain.Incident{}, fmt.Errorf("parse incident updated time: %w", err)
	}
	return incident, nil
}

func (tx *Tx) UpdateIncidentState(ctx context.Context, incident domain.Incident, expectedVersion int64) error {
	result, err := tx.tx.ExecContext(ctx, `UPDATE incidents SET status=?,version=?,updated_at=? WHERE id=? AND version=?`,
		incident.Status, incident.Version, incident.UpdatedAt.Format(time.RFC3339Nano), incident.ID, expectedVersion)
	if err != nil {
		return fmt.Errorf("update incident state: %w", classify(err))
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count incident update: %w", err)
	}
	if rows != 1 {
		return fmt.Errorf("incident %d version %d: %w", incident.ID, expectedVersion, domain.ErrVersion)
	}
	return nil
}

func (s *Store) ListIncidents(ctx context.Context, filter IncidentFilter) (IncidentPage, error) {
	allowed := map[string]struct{}{"declared_at": {}, "updated_at": {}, "severity": {}, "code": {}}
	page, err := filter.Page.Normalize(allowed, "updated_at")
	if err != nil {
		return IncidentPage{}, err
	}
	where := []string{"1=1"}
	args := make([]any, 0, 6)
	if filter.Status != "" {
		where = append(where, "status=?")
		args = append(args, filter.Status)
	}
	if filter.Region != "" {
		where = append(where, "region=?")
		args = append(args, filter.Region)
	}
	if filter.Search != "" {
		where = append(where, "(code LIKE ? OR title LIKE ?)")
		term := "%" + strings.ReplaceAll(filter.Search, "%", "\\%") + "%"
		args = append(args, term, term)
	}
	condition := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents WHERE `+condition, args...).Scan(&total); err != nil {
		return IncidentPage{}, fmt.Errorf("count incidents: %w", classify(err))
	}
	direction := "ASC"
	if page.Desc {
		direction = "DESC"
	}
	queryArgs := append(append([]any{}, args...), page.Limit, page.Offset)
	rows, err := s.db.QueryContext(ctx, `SELECT id,code,title,region,description,severity,status,version,declared_by,declared_at,updated_at FROM incidents WHERE `+
		condition+` ORDER BY `+page.Sort+` `+direction+`, id ASC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return IncidentPage{}, fmt.Errorf("list incidents: %w", classify(err))
	}
	defer rows.Close()
	items := make([]domain.Incident, 0, page.Limit)
	for rows.Next() {
		var item domain.Incident
		var declared, updated string
		if err := rows.Scan(&item.ID, &item.Code, &item.Title, &item.Region, &item.Description, &item.Severity,
			&item.Status, &item.Version, &item.DeclaredBy, &declared, &updated); err != nil {
			return IncidentPage{}, fmt.Errorf("scan incident list: %w", err)
		}
		item.DeclaredAt, _ = time.Parse(time.RFC3339Nano, declared)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return IncidentPage{}, fmt.Errorf("iterate incidents: %w", err)
	}
	return IncidentPage{Items: items, Total: total, Limit: page.Limit, Offset: page.Offset}, nil
}

func (tx *Tx) CountOpenMissions(ctx context.Context, incidentID int64) (int, error) {
	var count int
	err := tx.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM missions WHERE incident_id=? AND status NOT IN ('completed','cancelled')`, incidentID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count open missions: %w", classify(err))
	}
	return count, nil
}
