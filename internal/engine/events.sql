-- Additive to schema v1. Keep one position per participant and reason when
-- retention or revocation removes a notification, without keeping its content.
CREATE INDEX IF NOT EXISTS notification_events ON notifications(participant,reason,id);
CREATE TABLE IF NOT EXISTS event_gaps (
    participant TEXT NOT NULL REFERENCES participants(id),
    reason TEXT NOT NULL,
    last_deleted INTEGER NOT NULL,
    PRIMARY KEY (participant,reason)
);
CREATE TRIGGER IF NOT EXISTS record_event_gap AFTER DELETE ON notifications
BEGIN
    INSERT INTO event_gaps(participant,reason,last_deleted)
    VALUES (OLD.participant,OLD.reason,OLD.id)
    ON CONFLICT(participant,reason) DO UPDATE SET last_deleted=MAX(last_deleted,excluded.last_deleted);
END;

-- Channel subscriptions must never see a retention gap from another channel.
CREATE TABLE IF NOT EXISTS channel_event_gaps (
    participant TEXT NOT NULL REFERENCES participants(id),
    reason TEXT NOT NULL,
    conversation TEXT NOT NULL,
    last_deleted INTEGER NOT NULL,
    PRIMARY KEY (participant,reason,conversation)
);
-- Retention deletes the parent message before SQLite cascades to notifications.
CREATE TRIGGER IF NOT EXISTS channel_gap_on_expiry BEFORE DELETE ON messages
BEGIN
    INSERT INTO channel_event_gaps(participant,reason,conversation,last_deleted)
    SELECT participant,reason,OLD.conversation,id FROM notifications WHERE message=OLD.id
    ON CONFLICT(participant,reason,conversation) DO UPDATE SET last_deleted=MAX(last_deleted,excluded.last_deleted);
END;
-- On membership removal the message still exists. Keep the gap for a rejoin.
CREATE TRIGGER IF NOT EXISTS channel_gap_on_removal AFTER DELETE ON notifications
BEGIN
    INSERT INTO channel_event_gaps(participant,reason,conversation,last_deleted)
    SELECT OLD.participant,OLD.reason,conversation,OLD.id FROM messages WHERE id=OLD.message
    ON CONFLICT(participant,reason,conversation) DO UPDATE SET last_deleted=MAX(last_deleted,excluded.last_deleted);
END;

-- Deduplication survives message expiry without retaining webhook content.
CREATE TABLE IF NOT EXISTS github_deliveries (
    delivery TEXT PRIMARY KEY,
    digest TEXT NOT NULL UNIQUE,
    created INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS github_deliveries_created ON github_deliveries(created);

-- Only the newest publishable version of a PR is queued. A null due time
-- retains the GitHub update watermark after cancellation or publication.
CREATE TABLE IF NOT EXISTS github_reviews (
    pr TEXT PRIMARY KEY,
    updated INTEGER NOT NULL,
    cancelled INTEGER NOT NULL DEFAULT 0,
    due INTEGER,
    request BLOB,
    CHECK ((due IS NULL) = (request IS NULL))
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS github_due ON github_reviews(due) WHERE due IS NOT NULL;
-- One irreversible fingerprint per published (repository, PR number, SHA).
CREATE TABLE IF NOT EXISTS github_published (
    fingerprint BLOB PRIMARY KEY
) WITHOUT ROWID;
