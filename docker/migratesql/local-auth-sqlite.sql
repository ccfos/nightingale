-- Run once on an existing database without the password-policy slot.
-- If a preview version already created objects, use PRAGMA table_info to
-- determine which column additions still need to be executed.
-- For a preview local_auth_states table, add only missing flags:
-- ALTER TABLE local_auth_states ADD COLUMN envelope_v3_ready integer NOT NULL DEFAULT 0;
-- ALTER TABLE local_auth_states ADD COLUMN disable_legacy_rsa integer NOT NULL DEFAULT 0;
-- ALTER TABLE local_auth_states ADD COLUMN report_stopped integer NOT NULL DEFAULT 0;
-- ALTER TABLE local_auth_states ADD COLUMN session_signing_key varchar(64);
-- ALTER TABLE local_auth_states ADD COLUMN mcp_signing_key varchar(64);
-- ALTER TABLE local_auth_states ADD COLUMN report_username varchar(191) NOT NULL DEFAULT '';
BEGIN IMMEDIATE;
ALTER TABLE configs ADD COLUMN password_policy_slot integer;
CREATE UNIQUE INDEX IF NOT EXISTS uniq_configs_password_policy ON configs (password_policy_slot);

CREATE TABLE IF NOT EXISTS local_auth_states (
    id integer PRIMARY KEY,
    envelope_pem text,
    session_signing_key varchar(64),
    mcp_signing_key varchar(64),
    envelope_v3_ready integer NOT NULL DEFAULT 0,
    disable_legacy_rsa integer NOT NULL DEFAULT 0,
    report_stopped integer NOT NULL DEFAULT 0,
    report_username varchar(191) NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS password_policy_archives (
    id integer PRIMARY KEY,
    ckey varchar(191) NOT NULL,
    cval text,
    archived_at integer NOT NULL
);

COMMIT;
