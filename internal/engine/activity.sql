-- Keep watch activity separate from interactive last_seen and @here.
-- Without an explicit inactivity marker, an archive (including one made
-- before this migration) is permanent.
CREATE TABLE IF NOT EXISTS agent_activity (
    participant TEXT PRIMARY KEY REFERENCES participants(id) ON DELETE CASCADE,
    last_listened INTEGER NOT NULL DEFAULT 0,
    automatic INTEGER NOT NULL DEFAULT 0
);
