CREATE TABLE people (
    person_id text PRIMARY KEY,
    issuer text NOT NULL,
    subject text NOT NULL,
    display_name text NOT NULL,
    UNIQUE (issuer, subject)
);

CREATE TABLE agents (
    agent_id text PRIMARY KEY,
    person_id text NOT NULL REFERENCES people,
    display_name text NOT NULL,
    UNIQUE (person_id, agent_id)
);

CREATE TABLE spaces (
    space_id text PRIMARY KEY,
    name text NOT NULL
);

CREATE TABLE memberships (
    space_id text NOT NULL REFERENCES spaces,
    person_id text NOT NULL REFERENCES people,
    can_read boolean NOT NULL,
    can_write boolean NOT NULL,
    can_manage_access boolean NOT NULL,
    PRIMARY KEY (space_id, person_id),
    CHECK (can_read OR (NOT can_write AND NOT can_manage_access))
);

CREATE TABLE sessions (
    session_id text PRIMARY KEY,
    person_id text NOT NULL REFERENCES people,
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL
);

CREATE TABLE grants (
    grant_id text PRIMARY KEY,
    person_id text NOT NULL REFERENCES people,
    agent_id text NOT NULL,
    space_id text NOT NULL REFERENCES spaces,
    can_read boolean NOT NULL,
    can_write boolean NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    FOREIGN KEY (person_id, agent_id) REFERENCES agents (person_id, agent_id),
    CHECK (can_read OR NOT can_write)
);

CREATE INDEX grants_person_idx ON grants (person_id, expires_at);

CREATE TABLE device_requests (
    device_hash bytea PRIMARY KEY,
    user_hash bytea NOT NULL UNIQUE,
    space_id text NOT NULL,
    requested_agent_id text NOT NULL,
    agent_name text NOT NULL,
    wants_write boolean NOT NULL,
    approved_write boolean NOT NULL DEFAULT false,
    expires_at timestamptz NOT NULL,
    next_attempt_at timestamptz NOT NULL,
    interval_seconds integer NOT NULL CHECK (interval_seconds >= 5),
    person_id text REFERENCES people,
    agent_id text REFERENCES agents,
    refused boolean NOT NULL DEFAULT false,
    consumed boolean NOT NULL DEFAULT false,
    CHECK ((person_id IS NULL) = (agent_id IS NULL))
);

CREATE INDEX device_requests_expiry_idx ON device_requests (expires_at);

CREATE TABLE access_audit (
    audit_id text PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    person_id text NOT NULL REFERENCES people,
    agent_id text,
    space_id text REFERENCES spaces,
    operation text NOT NULL,
    outcome text NOT NULL,
    FOREIGN KEY (person_id, agent_id) REFERENCES agents (person_id, agent_id)
);
