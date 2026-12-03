BEGIN;

CREATE TABLE IF NOT EXISTS local_auth_states (
    id bigint PRIMARY KEY,
    envelope_pem text,
    envelope_ready boolean NOT NULL DEFAULT false,
    disable_legacy_rsa boolean NOT NULL DEFAULT false
);

CREATE TABLE IF NOT EXISTS password_policy_archives (
    id bigint PRIMARY KEY,
    ckey varchar(191) NOT NULL,
    cval text,
    archived_at bigint NOT NULL
);

ALTER TABLE local_auth_states ADD COLUMN IF NOT EXISTS envelope_ready boolean NOT NULL DEFAULT false;
ALTER TABLE local_auth_states ADD COLUMN IF NOT EXISTS disable_legacy_rsa boolean NOT NULL DEFAULT false;
ALTER TABLE configs ADD COLUMN IF NOT EXISTS password_policy_slot bigint;
CREATE UNIQUE INDEX IF NOT EXISTS uniq_configs_password_policy ON configs (password_policy_slot);
COMMIT;
