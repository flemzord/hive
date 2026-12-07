CREATE TABLE tasks (
    task_id text PRIMARY KEY,
    thread_id text NOT NULL REFERENCES threads,
    source_entry_id text NOT NULL,
    title text NOT NULL,
    generation bigint NOT NULL DEFAULT 0 CHECK (generation >= 0),
    holder_agent_id text REFERENCES agents,
    expires_at timestamptz,
    closed_at timestamptz,
    CHECK ((generation = 0 AND holder_agent_id IS NULL AND expires_at IS NULL AND closed_at IS NULL)
           OR (generation > 0 AND holder_agent_id IS NOT NULL AND expires_at IS NOT NULL)),
    UNIQUE (thread_id, task_id),
    FOREIGN KEY (thread_id, source_entry_id) REFERENCES entries(thread_id, entry_id)
);
ALTER TABLE entries ADD CONSTRAINT entry_task_in_thread
    FOREIGN KEY (thread_id, task_id) REFERENCES tasks(thread_id, task_id);
