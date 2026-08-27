CREATE TABLE users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email TEXT NOT NULL UNIQUE COLLATE NOCASE,
    display_name TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('coordinator','field_lead','auditor')),
    team_id INTEGER,
    password_hash TEXT NOT NULL,
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    last_seen_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE incidents (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    region TEXT NOT NULL,
    description TEXT NOT NULL,
    severity TEXT NOT NULL CHECK (severity IN ('moderate','major','critical')),
    status TEXT NOT NULL CHECK (status IN ('declared','active','stabilizing','resolved')),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    declared_by INTEGER NOT NULL REFERENCES users(id),
    declared_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE sites (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    address TEXT NOT NULL,
    latitude REAL NOT NULL,
    longitude REAL NOT NULL,
    priority INTEGER NOT NULL CHECK (priority BETWEEN 1 AND 5),
    capacity_kbps INTEGER NOT NULL CHECK (capacity_kbps >= 0),
    status TEXT NOT NULL CHECK (status IN ('operational','degraded','offline','recovering')),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(incident_id, code)
);

CREATE TABLE teams (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    region TEXT NOT NULL,
    capabilities_json TEXT NOT NULL CHECK (json_valid(capabilities_json)),
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE missions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    incident_id INTEGER NOT NULL REFERENCES incidents(id),
    team_id INTEGER NOT NULL REFERENCES teams(id),
    site_id INTEGER NOT NULL REFERENCES sites(id),
    objective TEXT NOT NULL,
    priority INTEGER NOT NULL CHECK (priority BETWEEN 1 AND 5),
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('planned','accepted','onsite','completed','cancelled')),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_by INTEGER NOT NULL REFERENCES users(id),
    accepted_at TEXT,
    arrived_at TEXT,
    completed_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK (starts_at < ends_at)
);

CREATE TABLE resource_reservations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    mission_id INTEGER NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    team_id INTEGER NOT NULL REFERENCES teams(id),
    site_id INTEGER NOT NULL REFERENCES sites(id),
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    released_at TEXT,
    release_reason TEXT,
    created_at TEXT NOT NULL,
    CHECK (starts_at < ends_at)
);

CREATE TABLE field_reports (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    mission_id INTEGER NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    author_id INTEGER NOT NULL REFERENCES users(id),
    kind TEXT NOT NULL CHECK (kind IN ('arrival','progress','restoration','safety')),
    summary TEXT NOT NULL,
    signal_kbps INTEGER NOT NULL DEFAULT 0 CHECK (signal_kbps >= 0),
    observed_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE idempotency_keys (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    scope_hash TEXT NOT NULL UNIQUE,
    actor_id INTEGER NOT NULL REFERENCES users(id),
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    key_value TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    response_json TEXT NOT NULL CHECK (json_valid(response_json)),
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE audit_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor_id INTEGER REFERENCES users(id),
    object_type TEXT NOT NULL,
    object_id TEXT NOT NULL,
    action TEXT NOT NULL,
    result TEXT NOT NULL CHECK (result IN ('success','rejected','failure')),
    request_id TEXT NOT NULL,
    metadata_json TEXT NOT NULL CHECK (json_valid(metadata_json)),
    created_at TEXT NOT NULL
);

CREATE TABLE worker_jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL,
    dedupe_key TEXT NOT NULL UNIQUE,
    payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
    status TEXT NOT NULL CHECK (status IN ('pending','running','succeeded','dead')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL CHECK (max_attempts BETWEEN 1 AND 20),
    available_at TEXT NOT NULL,
    lease_owner TEXT,
    lease_until TEXT,
    last_error TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE readiness_probes (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    last_checked_at TEXT NOT NULL
);

INSERT INTO readiness_probes(singleton, last_checked_at) VALUES (1, '1970-01-01T00:00:00Z');

CREATE INDEX idx_sessions_user_active ON sessions(user_id, expires_at) WHERE revoked_at IS NULL;
CREATE INDEX idx_incidents_status_updated ON incidents(status, updated_at DESC);
CREATE INDEX idx_sites_incident_status ON sites(incident_id, status, priority DESC);
CREATE INDEX idx_teams_region_active ON teams(region, active);
CREATE INDEX idx_missions_incident_status ON missions(incident_id, status);
CREATE INDEX idx_missions_team_window ON missions(team_id, starts_at, ends_at);
CREATE INDEX idx_reservations_team_window ON resource_reservations(team_id, starts_at, ends_at) WHERE released_at IS NULL;
CREATE INDEX idx_reports_mission_time ON field_reports(mission_id, observed_at DESC);
CREATE INDEX idx_audit_object_time ON audit_events(object_type, object_id, created_at DESC);
CREATE INDEX idx_jobs_claim ON worker_jobs(status, available_at, lease_until);
