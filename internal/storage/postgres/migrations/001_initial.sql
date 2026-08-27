CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE IF NOT EXISTS schema_migrations (
    version bigint PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sites (
    id uuid PRIMARY KEY,
    code text NOT NULL UNIQUE,
    name text NOT NULL,
    timezone text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS users (
    id uuid PRIMARY KEY,
    email text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    role text NOT NULL CHECK (role IN ('operator','engineer','researcher','auditor')),
    site_id uuid NOT NULL REFERENCES sites(id),
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS users_site_role_idx ON users(site_id, role) WHERE active;

CREATE TABLE IF NOT EXISTS sessions (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash text NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > created_at)
);
CREATE INDEX IF NOT EXISTS sessions_user_active_idx ON sessions(user_id, expires_at) WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS launch_campaigns (
    id uuid PRIMARY KEY,
    site_id uuid NOT NULL REFERENCES sites(id),
    name text NOT NULL,
    status text NOT NULL CHECK (status IN ('draft','approved','active','completed','cancelled')),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    created_by uuid NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (starts_at < ends_at),
    UNIQUE(site_id, name, starts_at)
);
CREATE INDEX IF NOT EXISTS campaigns_site_status_time_idx ON launch_campaigns(site_id, status, starts_at, ends_at);

CREATE TABLE IF NOT EXISTS launch_windows (
    id uuid PRIMARY KEY,
    campaign_id uuid NOT NULL REFERENCES launch_campaigns(id),
    pad_code text NOT NULL,
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    status text NOT NULL CHECK (status IN ('planned','armed','running','closed','cancelled')),
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (starts_at < ends_at)
);
CREATE INDEX IF NOT EXISTS windows_campaign_status_idx ON launch_windows(campaign_id, status);
CREATE INDEX IF NOT EXISTS windows_pad_time_idx ON launch_windows(pad_code, starts_at, ends_at);

CREATE TABLE IF NOT EXISTS sensor_stations (
    id uuid PRIMARY KEY,
    site_id uuid NOT NULL REFERENCES sites(id),
    code text NOT NULL,
    status text NOT NULL CHECK (status IN ('offline','calibrating','ready','suspended')),
    capabilities text[] NOT NULL DEFAULT '{}',
    calibration_due timestamptz NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(site_id, code)
);
CREATE INDEX IF NOT EXISTS stations_site_status_due_idx ON sensor_stations(site_id, status, calibration_due);

CREATE TABLE IF NOT EXISTS calibration_runs (
    id uuid PRIMARY KEY,
    station_id uuid NOT NULL REFERENCES sensor_stations(id),
    station_version bigint NOT NULL,
    status text NOT NULL CHECK (status IN ('pending','running','passed','failed')),
    started_at timestamptz,
    finished_at timestamptz,
    report text NOT NULL DEFAULT '',
    created_by uuid NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS calibration_station_created_idx ON calibration_runs(station_id, created_at DESC);

CREATE TABLE IF NOT EXISTS monitoring_runs (
    id uuid PRIMARY KEY,
    window_id uuid NOT NULL REFERENCES launch_windows(id),
    station_id uuid NOT NULL REFERENCES sensor_stations(id),
    status text NOT NULL CHECK (status IN ('pending','claimed','running','completed','failed','cancelled')),
    owner text NOT NULL DEFAULT '',
    lease_until timestamptz,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error text NOT NULL DEFAULT '',
    version bigint NOT NULL DEFAULT 1,
    started_at timestamptz,
    finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(window_id, station_id)
);
CREATE INDEX IF NOT EXISTS monitoring_claim_idx ON monitoring_runs(status, lease_until, created_at);
CREATE INDEX IF NOT EXISTS monitoring_window_idx ON monitoring_runs(window_id, status);

CREATE TABLE IF NOT EXISTS seismic_observations (
    id uuid PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES monitoring_runs(id),
    batch_key text NOT NULL,
    sequence bigint NOT NULL CHECK (sequence > 0),
    observed_at timestamptz NOT NULL,
    peak_velocity double precision NOT NULL CHECK (peak_velocity >= 0),
    quality text NOT NULL,
    payload bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(run_id, batch_key, sequence)
);
CREATE INDEX IF NOT EXISTS observations_run_time_idx ON seismic_observations(run_id, observed_at, sequence);

CREATE TABLE IF NOT EXISTS anomalies (
    id uuid PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES monitoring_runs(id),
    observation_id uuid NOT NULL REFERENCES seismic_observations(id),
    severity text NOT NULL CHECK (severity IN ('low','medium','high','critical')),
    status text NOT NULL CHECK (status IN ('open','claimed','mitigating','resolved','closed','escalated')),
    owner_id uuid REFERENCES users(id),
    required_reviews integer NOT NULL CHECK (required_reviews BETWEEN 1 AND 2),
    completed_reviews integer NOT NULL DEFAULT 0 CHECK (completed_reviews >= 0),
    deadline timestamptz NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(observation_id)
);
CREATE INDEX IF NOT EXISTS anomalies_status_deadline_idx ON anomalies(status, deadline);
CREATE INDEX IF NOT EXISTS anomalies_owner_idx ON anomalies(owner_id, status) WHERE owner_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS response_actions (
    id uuid PRIMARY KEY,
    anomaly_id uuid NOT NULL REFERENCES anomalies(id),
    actor_id uuid NOT NULL REFERENCES users(id),
    kind text NOT NULL,
    result text NOT NULL,
    notes text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS response_anomaly_created_idx ON response_actions(anomaly_id, created_at);

CREATE TABLE IF NOT EXISTS anomaly_reviews (
    anomaly_id uuid NOT NULL REFERENCES anomalies(id),
    reviewer_id uuid NOT NULL REFERENCES users(id),
    decision text NOT NULL CHECK (decision IN ('approve','reject')),
    notes text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(anomaly_id, reviewer_id)
);

CREATE TABLE IF NOT EXISTS audit_events (
    id uuid PRIMARY KEY,
    request_id text NOT NULL,
    actor_id text NOT NULL,
    site_id uuid NOT NULL REFERENCES sites(id),
    object_type text NOT NULL,
    object_id text NOT NULL,
    action text NOT NULL,
    result text NOT NULL,
    metadata jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS audit_site_object_idx ON audit_events(site_id, object_type, object_id, created_at DESC);
CREATE INDEX IF NOT EXISTS audit_request_idx ON audit_events(request_id);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    scope text NOT NULL,
    key text NOT NULL,
    fingerprint text NOT NULL,
    response text NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(scope, key)
);
CREATE INDEX IF NOT EXISTS idempotency_expiry_idx ON idempotency_keys(expires_at);

CREATE TABLE IF NOT EXISTS background_jobs (
    id bigserial PRIMARY KEY,
    kind text NOT NULL,
    object_id text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','claimed','completed','failed')),
    owner text NOT NULL DEFAULT '',
    lease_until timestamptz,
    attempts integer NOT NULL DEFAULT 0,
    last_error text NOT NULL DEFAULT '',
    available_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(kind, object_id)
);
CREATE INDEX IF NOT EXISTS jobs_claim_idx ON background_jobs(status, available_at, lease_until, id);

INSERT INTO schema_migrations(version) VALUES (1) ON CONFLICT DO NOTHING;
