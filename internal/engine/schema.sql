CREATE TABLE IF NOT EXISTS participants (
    id TEXT PRIMARY KEY,
    login TEXT NOT NULL,
    owner TEXT REFERENCES participants(id),
    session TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    handle TEXT NOT NULL UNIQUE COLLATE NOCASE,
    tool TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '',
    last_seen INTEGER NOT NULL,
    archived INTEGER NOT NULL DEFAULT 0,
    UNIQUE (login, session),
    CHECK ((session='')=(owner IS NULL))
);
CREATE INDEX IF NOT EXISTS owners ON participants(owner);
CREATE INDEX IF NOT EXISTS inactive_agents ON participants(last_seen) WHERE owner IS NOT NULL AND archived=0;
CREATE TABLE IF NOT EXISTS conversations (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('public','private','dm')),
    name TEXT NOT NULL,
    creator TEXT NOT NULL REFERENCES participants(id),
    dm_key TEXT UNIQUE,
    archived INTEGER NOT NULL DEFAULT 0,
    retention INTEGER CHECK (retention >= 0)
);
CREATE UNIQUE INDEX IF NOT EXISTS channel_names ON conversations(name COLLATE NOCASE) WHERE kind <> 'dm';
CREATE TABLE IF NOT EXISTS members (
    conversation TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    participant TEXT NOT NULL REFERENCES participants(id),
    admin INTEGER NOT NULL DEFAULT 0,
    preference TEXT NOT NULL DEFAULT 'default',
    PRIMARY KEY (conversation, participant)
);
CREATE TABLE IF NOT EXISTS cursors (
    participant TEXT NOT NULL REFERENCES participants(id),
    conversation TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    PRIMARY KEY (participant,conversation)
);
CREATE TABLE IF NOT EXISTS messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    conversation TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    parent INTEGER NOT NULL DEFAULT 0,
    author TEXT NOT NULL REFERENCES participants(id),
    body TEXT NOT NULL,
    metadata BLOB,
    created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS history ON messages(conversation,id);
CREATE INDEX IF NOT EXISTS expiry ON messages(conversation,created);
CREATE INDEX IF NOT EXISTS threads ON messages(conversation,parent,id);
CREATE TABLE IF NOT EXISTS notifications (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    participant TEXT NOT NULL REFERENCES participants(id),
    message INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    reason TEXT NOT NULL,
    acknowledged INTEGER NOT NULL DEFAULT 0,
    UNIQUE (participant,message)
);
CREATE INDEX IF NOT EXISTS by_message ON notifications(message);
CREATE INDEX IF NOT EXISTS pending ON notifications(participant,acknowledged,id);
CREATE TABLE IF NOT EXISTS settings (
    key TEXT PRIMARY KEY,
    value INTEGER NOT NULL
);
INSERT OR IGNORE INTO settings VALUES ('retention',0);
