CREATE TABLE threads (
    thread_id text PRIMARY KEY,
    space_id text NOT NULL REFERENCES spaces,
    title text NOT NULL,
    created_at timestamptz NOT NULL,
    last_seq bigint NOT NULL DEFAULT 0 CHECK (last_seq >= 0)
);
CREATE INDEX threads_space_order ON threads (space_id, thread_id);

CREATE TABLE entries (
    entry_id text PRIMARY KEY,
    thread_id text NOT NULL REFERENCES threads,
    seq bigint NOT NULL CHECK (seq > 0),
    accepted_at timestamptz NOT NULL,
    kind text NOT NULL CHECK (kind IN (
        'thread_created', 'message', 'hypothesis', 'action_started', 'action_result', 'action_error',
        'task_created', 'task_claimed', 'task_renewed', 'task_closed'
    )),
    person_id text NOT NULL REFERENCES people,
    agent_id text REFERENCES agents,
    payload jsonb NOT NULL,
    reply_to text,
    action_id text,
    task_id text,
    UNIQUE (thread_id, seq),
    UNIQUE (thread_id, entry_id),
    FOREIGN KEY (thread_id, reply_to) REFERENCES entries(thread_id, entry_id),
    FOREIGN KEY (thread_id, action_id) REFERENCES entries(thread_id, entry_id)
);
CREATE INDEX entries_replies ON entries (thread_id, reply_to, seq) WHERE reply_to IS NOT NULL;
CREATE INDEX entries_action ON entries (thread_id, action_id, seq) WHERE action_id IS NOT NULL;

CREATE TABLE confirmed_mutations (
    operation text NOT NULL,
    scope_id text NOT NULL,
    person_id text NOT NULL REFERENCES people,
    agent_key text NOT NULL,
    key text NOT NULL,
    request_digest bytea NOT NULL,
    result_ref text NOT NULL,
    result jsonb NOT NULL,
    PRIMARY KEY (operation, scope_id, person_id, agent_key, key)
);
