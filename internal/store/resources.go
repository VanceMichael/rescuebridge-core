package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

func (s *Store) CreateSite(ctx context.Context, site domain.Site) (domain.Site, error) {
	now := site.UpdatedAt.UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `INSERT INTO sites(incident_id,code,name,address,latitude,longitude,priority,capacity_kbps,status,version,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, site.IncidentID, site.Code, site.Name, site.Address, site.Latitude, site.Longitude, site.Priority, site.CapacityKbps, site.Status, site.Version, now, now)
	if err != nil {
		return domain.Site{}, fmt.Errorf("create site: %w", classify(err))
	}
	site.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Site{}, fmt.Errorf("read site id: %w", err)
	}
	return site, nil
}

func (s *Store) Site(ctx context.Context, id int64) (domain.Site, error) {
	return siteByID(ctx, s.db, id)
}
func (tx *Tx) Site(ctx context.Context, id int64) (domain.Site, error) {
	return siteByID(ctx, tx.tx, id)
}

func siteByID(ctx context.Context, q querier, id int64) (domain.Site, error) {
	var site domain.Site
	var created, updated string
	err := q.QueryRowContext(ctx, `SELECT id,incident_id,code,name,address,latitude,longitude,priority,capacity_kbps,status,version,created_at,updated_at FROM sites WHERE id=?`, id).
		Scan(&site.ID, &site.IncidentID, &site.Code, &site.Name, &site.Address, &site.Latitude, &site.Longitude, &site.Priority, &site.CapacityKbps, &site.Status, &site.Version, &created, &updated)
	if err != nil {
		return domain.Site{}, fmt.Errorf("find site: %w", classify(err))
	}
	site.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return site, nil
}

func (tx *Tx) UpdateSiteState(ctx context.Context, site domain.Site, expectedVersion int64) error {
	result, err := tx.tx.ExecContext(ctx, `UPDATE sites SET status=?,version=?,updated_at=? WHERE id=? AND version=?`, site.Status, site.Version, site.UpdatedAt.Format(time.RFC3339Nano), site.ID, expectedVersion)
	if err != nil {
		return fmt.Errorf("update site state: %w", classify(err))
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("site %d version %d: %w", site.ID, expectedVersion, domain.ErrVersion)
	}
	return nil
}

func (s *Store) CreateTeam(ctx context.Context, team domain.Team) (domain.Team, error) {
	capabilities, err := json.Marshal(team.Capabilities)
	if err != nil {
		return domain.Team{}, fmt.Errorf("encode capabilities: %w", err)
	}
	created := team.CreatedAt.UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `INSERT INTO teams(code,name,region,capabilities_json,active,version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		team.Code, team.Name, team.Region, capabilities, team.Active, team.Version, created, created)
	if err != nil {
		return domain.Team{}, fmt.Errorf("create team: %w", classify(err))
	}
	team.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Team{}, fmt.Errorf("read team id: %w", err)
	}
	return team, nil
}

func (s *Store) Team(ctx context.Context, id int64) (domain.Team, error) {
	return teamByID(ctx, s.db, id)
}
func (tx *Tx) Team(ctx context.Context, id int64) (domain.Team, error) {
	return teamByID(ctx, tx.tx, id)
}

func teamByID(ctx context.Context, q querier, id int64) (domain.Team, error) {
	var team domain.Team
	var capabilities []byte
	var created, updated string
	err := q.QueryRowContext(ctx, `SELECT id,code,name,region,capabilities_json,active,version,created_at,updated_at FROM teams WHERE id=?`, id).
		Scan(&team.ID, &team.Code, &team.Name, &team.Region, &capabilities, &team.Active, &team.Version, &created, &updated)
	if err != nil {
		return domain.Team{}, fmt.Errorf("find team: %w", classify(err))
	}
	if err := json.Unmarshal(capabilities, &team.Capabilities); err != nil {
		return domain.Team{}, fmt.Errorf("decode team capabilities: %w", err)
	}
	team.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return team, nil
}

func (tx *Tx) OverlappingReservations(ctx context.Context, teamID int64, startsAt, endsAt time.Time) (int, error) {
	key := fmt.Sprintf("team:%d", teamID)
	tx.store.overlapMu.RLock()
	if cached, ok := tx.store.overlapCache[key]; ok {
		tx.store.overlapMu.RUnlock()
		return cached, nil
	}
	tx.store.overlapMu.RUnlock()
	var count int
	err := tx.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM resource_reservations
		WHERE team_id=? AND released_at IS NULL AND starts_at < ? AND ? < ends_at`, teamID, endsAt.Format(time.RFC3339Nano), startsAt.Format(time.RFC3339Nano)).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count overlapping reservations: %w", classify(err))
	}
	tx.store.overlapMu.Lock()
	tx.store.overlapCache[key] = count
	tx.store.overlapMu.Unlock()
	return count, nil
}

func (tx *Tx) Reserve(ctx context.Context, mission domain.Mission, now time.Time) error {
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO resource_reservations(mission_id,team_id,site_id,starts_at,ends_at,created_at) VALUES(?,?,?,?,?,?)`,
		mission.ID, mission.TeamID, mission.SiteID, mission.StartsAt.Format(time.RFC3339Nano), mission.EndsAt.Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("reserve team and site: %w", classify(err))
	}
	tx.store.overlapMu.Lock()
	tx.store.overlapCache[fmt.Sprintf("team:%d", mission.TeamID)] = 1
	tx.store.overlapMu.Unlock()
	return nil
}

func (tx *Tx) ReleaseReservation(ctx context.Context, missionID int64, reason string, now time.Time) error {
	result, err := tx.tx.ExecContext(ctx, `UPDATE resource_reservations SET released_at=?,release_reason=? WHERE mission_id=? AND released_at IS NULL`, now.UTC().Format(time.RFC3339Nano), reason, missionID)
	if err != nil {
		return fmt.Errorf("release mission reservation: %w", classify(err))
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("mission %d reservation: %w", missionID, domain.ErrNotFound)
	}
	return nil
}

func scanNullableTime(value sql.NullString) *time.Time {
	if !value.Valid {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil
	}
	return &parsed
}
