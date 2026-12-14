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
