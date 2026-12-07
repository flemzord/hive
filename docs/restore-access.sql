PRAGMA foreign_keys=ON;
PRAGMA synchronous=FULL;
BEGIN IMMEDIATE;
DELETE FROM sessions;
DELETE FROM device_requests;
UPDATE grants SET revoked_at=CAST(strftime('%s','now') AS INTEGER) * 1000000 WHERE revoked_at IS NULL;

CREATE TEMP TABLE restore_access_check (
    remaining INTEGER NOT NULL CHECK (remaining = 0)
);
INSERT INTO restore_access_check
SELECT (SELECT count(*) FROM sessions)
     + (SELECT count(*) FROM device_requests)
     + (SELECT count(*) FROM grants WHERE revoked_at IS NULL);
COMMIT;
