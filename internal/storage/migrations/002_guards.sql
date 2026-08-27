CREATE UNIQUE INDEX one_active_mission_per_team_window_hint
ON missions(team_id, starts_at, ends_at)
WHERE status IN ('planned','accepted','onsite');

CREATE TRIGGER users_field_lead_requires_team_insert
BEFORE INSERT ON users
WHEN NEW.role = 'field_lead' AND NEW.team_id IS NULL
BEGIN
    SELECT RAISE(ABORT, 'field_lead requires team');
END;

CREATE TRIGGER field_report_requires_active_mission
BEFORE INSERT ON field_reports
WHEN NOT EXISTS (
    SELECT 1 FROM missions
    WHERE missions.id = NEW.mission_id AND missions.status IN ('accepted','onsite')
)
BEGIN
    SELECT RAISE(ABORT, 'field report requires accepted or onsite mission');
END;

CREATE TRIGGER users_field_lead_requires_team_update
BEFORE UPDATE OF role, team_id ON users
WHEN NEW.role = 'field_lead' AND NEW.team_id IS NULL
BEGIN
    SELECT RAISE(ABORT, 'field_lead requires team');
END;

CREATE TRIGGER mission_site_matches_incident
BEFORE INSERT ON missions
WHEN NOT EXISTS (
    SELECT 1 FROM sites
    WHERE sites.id = NEW.site_id AND sites.incident_id = NEW.incident_id
)
BEGIN
    SELECT RAISE(ABORT, 'mission site does not belong to incident');
END;
