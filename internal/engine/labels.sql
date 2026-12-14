-- Additive to schema v1. Only a thread root owns mutable labels.
CREATE TABLE IF NOT EXISTS thread_labels (
    root INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (root, key)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS labels_by_value ON thread_labels(key, value, root);
CREATE TABLE IF NOT EXISTS label_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    root INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    actor TEXT NOT NULL REFERENCES participants(id),
    key TEXT NOT NULL,
    old_value TEXT NOT NULL,
    new_value TEXT NOT NULL,
    created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS label_changes ON label_history(root, id);

-- Retention promotes the oldest surviving reply before deleting the root.
-- Carry current state forward, but expire the old audit trail with the root.
CREATE TRIGGER IF NOT EXISTS promote_thread_labels
AFTER UPDATE OF parent ON messages WHEN OLD.parent != 0 AND NEW.parent = 0
BEGIN
    UPDATE thread_labels SET root=NEW.id WHERE root=OLD.parent;
END;

-- One snapshot pair per atomic edit, independent of the number of listeners.
CREATE TABLE IF NOT EXISTS label_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    conversation TEXT NOT NULL REFERENCES conversations(id),
    root INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    actor TEXT NOT NULL REFERENCES participants(id),
    agent_chain INTEGER NOT NULL,
    previous TEXT NOT NULL,
    current_labels TEXT NOT NULL,
    created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS label_events_channel ON label_events(conversation,id);
CREATE INDEX IF NOT EXISTS label_events_root ON label_events(root);
CREATE TABLE IF NOT EXISTS label_event_gaps (
    conversation TEXT PRIMARY KEY,
    last_deleted INTEGER NOT NULL
);
CREATE TRIGGER IF NOT EXISTS record_label_gap AFTER DELETE ON label_events
BEGIN
    INSERT INTO label_event_gaps(conversation,last_deleted) VALUES(OLD.conversation,OLD.id)
    ON CONFLICT(conversation) DO UPDATE SET last_deleted=MAX(last_deleted,excluded.last_deleted);
END;
