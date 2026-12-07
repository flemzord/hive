CREATE TABLE people (
    person_id text PRIMARY KEY,
    issuer text NOT NULL,
    subject text NOT NULL,
    display_name text NOT NULL,
    UNIQUE (issuer, subject)
) STRICT;

CREATE TABLE agents (
    agent_id text PRIMARY KEY,
    person_id text NOT NULL REFERENCES people,
    display_name text NOT NULL,
    UNIQUE (person_id, agent_id)
) STRICT;

CREATE TABLE spaces (
    space_id text PRIMARY KEY,
    name text NOT NULL
) STRICT;

CREATE TABLE memberships (
    space_id text NOT NULL REFERENCES spaces,
    person_id text NOT NULL REFERENCES people,
    can_read integer NOT NULL CHECK (can_read IN (0, 1)),
    can_write integer NOT NULL CHECK (can_write IN (0, 1)),
    can_manage_access integer NOT NULL CHECK (can_manage_access IN (0, 1)),
    read_revocation_revision integer NOT NULL DEFAULT 0 CHECK (read_revocation_revision >= 0),
    PRIMARY KEY (space_id, person_id),
    CHECK (can_read OR (NOT can_write AND NOT can_manage_access))
) STRICT;

CREATE TABLE sessions (
    session_id text PRIMARY KEY,
    person_id text NOT NULL REFERENCES people,
    token_hash blob NOT NULL UNIQUE,
    expires_at integer NOT NULL
) STRICT;

CREATE TABLE grants (
    grant_id text PRIMARY KEY,
    person_id text NOT NULL REFERENCES people,
    agent_id text NOT NULL,
    space_id text NOT NULL REFERENCES spaces,
    can_read integer NOT NULL CHECK (can_read IN (0, 1)),
    can_write integer NOT NULL CHECK (can_write IN (0, 1)),
    token_hash blob NOT NULL UNIQUE,
    expires_at integer NOT NULL,
    revoked_at integer,
    FOREIGN KEY (person_id, agent_id) REFERENCES agents (person_id, agent_id),
    CHECK (can_read OR NOT can_write)
) STRICT;

CREATE INDEX grants_person_idx ON grants (person_id, expires_at);

CREATE TABLE device_requests (
    device_hash blob PRIMARY KEY,
    user_hash blob NOT NULL UNIQUE,
    space_id text NOT NULL,
    requested_agent_id text NOT NULL,
    agent_name text NOT NULL,
    wants_write integer NOT NULL CHECK (wants_write IN (0, 1)),
    approved_write integer NOT NULL DEFAULT 0 CHECK (approved_write IN (0, 1)),
    expires_at integer NOT NULL,
    next_attempt_at integer NOT NULL,
    interval_seconds integer NOT NULL CHECK (interval_seconds >= 5),
    person_id text REFERENCES people,
    agent_id text REFERENCES agents,
    refused integer NOT NULL DEFAULT 0 CHECK (refused IN (0, 1)),
    consumed integer NOT NULL DEFAULT 0 CHECK (consumed IN (0, 1)),
    CHECK ((person_id IS NULL) = (agent_id IS NULL))
) STRICT;

CREATE INDEX device_requests_expiry_idx ON device_requests (expires_at);

CREATE TABLE access_audit (
    audit_id text PRIMARY KEY,
    occurred_at integer NOT NULL,
    person_id text NOT NULL REFERENCES people,
    agent_id text,
    space_id text REFERENCES spaces,
    operation text NOT NULL,
    outcome text NOT NULL,
    FOREIGN KEY (person_id, agent_id) REFERENCES agents (person_id, agent_id)
) STRICT;

CREATE TABLE threads (
    thread_id text PRIMARY KEY,
    space_id text NOT NULL REFERENCES spaces,
    title text NOT NULL,
    created_at integer NOT NULL,
    last_seq integer NOT NULL DEFAULT 0 CHECK (last_seq >= 0)
) STRICT;
CREATE INDEX threads_space_order ON threads (space_id, thread_id);

CREATE TABLE entries (
    entry_id text PRIMARY KEY,
    thread_id text NOT NULL REFERENCES threads,
    seq integer NOT NULL CHECK (seq > 0),
    accepted_at integer NOT NULL,
    kind text NOT NULL CHECK (kind IN (
        'thread_created', 'message', 'hypothesis', 'action_started', 'action_result', 'action_error',
        'task_created', 'task_claimed', 'task_renewed', 'task_closed'
    )),
    person_id text NOT NULL REFERENCES people,
    agent_id text REFERENCES agents,
    payload text NOT NULL CHECK (json_valid(payload)),
    reply_to text,
    action_id text,
    task_id text,
    UNIQUE (thread_id, seq),
    UNIQUE (thread_id, entry_id),
    FOREIGN KEY (thread_id, reply_to) REFERENCES entries(thread_id, entry_id),
    FOREIGN KEY (thread_id, action_id) REFERENCES entries(thread_id, entry_id),
    FOREIGN KEY (thread_id, task_id) REFERENCES tasks(thread_id, task_id),
    FOREIGN KEY (person_id, agent_id) REFERENCES agents(person_id, agent_id)
) STRICT;
CREATE INDEX entries_replies ON entries (thread_id, reply_to, seq) WHERE reply_to IS NOT NULL;
CREATE INDEX entries_action ON entries (thread_id, action_id, seq) WHERE action_id IS NOT NULL;

CREATE TABLE confirmed_mutations (
    operation text NOT NULL,
    scope_id text NOT NULL,
    person_id text NOT NULL REFERENCES people,
    agent_key text NOT NULL,
    key text NOT NULL,
    request_digest blob NOT NULL,
    result_ref text NOT NULL,
    result text NOT NULL CHECK (json_valid(result)),
    PRIMARY KEY (operation, scope_id, person_id, agent_key, key)
) STRICT;

CREATE TABLE tasks (
    task_id text PRIMARY KEY,
    thread_id text NOT NULL REFERENCES threads,
    source_entry_id text NOT NULL,
    title text NOT NULL,
    generation integer NOT NULL DEFAULT 0 CHECK (generation >= 0),
    holder_agent_id text REFERENCES agents,
    expires_at integer,
    closed_at integer,
    CHECK ((generation = 0 AND holder_agent_id IS NULL AND expires_at IS NULL AND closed_at IS NULL)
           OR (generation > 0 AND holder_agent_id IS NOT NULL AND expires_at IS NOT NULL)),
    UNIQUE (thread_id, task_id),
    FOREIGN KEY (thread_id, source_entry_id) REFERENCES entries(thread_id, entry_id)
) STRICT;

CREATE TABLE mentions (
    entry_id text NOT NULL REFERENCES entries,
    recipient_kind text NOT NULL CHECK (recipient_kind IN ('person','agent')),
    recipient_id text NOT NULL,
    PRIMARY KEY (entry_id, recipient_kind, recipient_id)
) STRICT;
CREATE INDEX mentions_recipient ON mentions (recipient_kind, recipient_id, entry_id);

CREATE TABLE read_positions (
    person_id text NOT NULL REFERENCES people,
    agent_id text NOT NULL REFERENCES agents,
    thread_id text NOT NULL REFERENCES threads,
    issued_through integer NOT NULL DEFAULT 0,
    ack_through integer NOT NULL DEFAULT 0,
    CHECK (ack_through >= 0 AND issued_through >= ack_through),
    PRIMARY KEY (person_id, agent_id, thread_id),
    FOREIGN KEY (person_id, agent_id) REFERENCES agents(person_id, agent_id)
) STRICT;
