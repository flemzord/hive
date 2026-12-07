CREATE TABLE mentions (
    entry_id text NOT NULL REFERENCES entries,
    recipient_kind text NOT NULL CHECK (recipient_kind IN ('person','agent')),
    recipient_id text NOT NULL,
    PRIMARY KEY (entry_id, recipient_kind, recipient_id)
);
CREATE INDEX mentions_recipient ON mentions (recipient_kind, recipient_id, entry_id);

CREATE TABLE read_positions (
    person_id text NOT NULL REFERENCES people,
    agent_id text NOT NULL REFERENCES agents,
    thread_id text NOT NULL REFERENCES threads,
    issued_through bigint NOT NULL DEFAULT 0,
    ack_through bigint NOT NULL DEFAULT 0,
    CHECK (ack_through >= 0 AND issued_through >= ack_through),
    PRIMARY KEY (person_id, agent_id, thread_id)
);
