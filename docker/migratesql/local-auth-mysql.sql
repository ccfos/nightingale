CREATE TABLE IF NOT EXISTS local_auth_states (
    id bigint PRIMARY KEY,
    envelope_pem text,
    envelope_v3_ready tinyint(1) NOT NULL DEFAULT 0,
    disable_legacy_rsa tinyint(1) NOT NULL DEFAULT 0,
    report_stopped tinyint(1) NOT NULL DEFAULT 0,
    report_username varchar(191) NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS password_policy_archives (
    id bigint PRIMARY KEY,
    ckey varchar(191) NOT NULL,
    cval text,
    archived_at bigint NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

SET @n9e_ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'configs' AND column_name = 'password_policy_slot'),
    'SELECT 1', 'ALTER TABLE configs ADD COLUMN password_policy_slot bigint');
PREPARE n9e_ddl FROM @n9e_ddl;
EXECUTE n9e_ddl;
DEALLOCATE PREPARE n9e_ddl;

SET @n9e_ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'local_auth_states' AND column_name = 'envelope_v3_ready'),
    'SELECT 1', 'ALTER TABLE local_auth_states ADD COLUMN envelope_v3_ready tinyint(1) NOT NULL DEFAULT 0');
PREPARE n9e_ddl FROM @n9e_ddl;
EXECUTE n9e_ddl;
DEALLOCATE PREPARE n9e_ddl;

SET @n9e_ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'local_auth_states' AND column_name = 'disable_legacy_rsa'),
    'SELECT 1', 'ALTER TABLE local_auth_states ADD COLUMN disable_legacy_rsa tinyint(1) NOT NULL DEFAULT 0');
PREPARE n9e_ddl FROM @n9e_ddl;
EXECUTE n9e_ddl;
DEALLOCATE PREPARE n9e_ddl;

SET @n9e_ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'local_auth_states' AND column_name = 'report_stopped'),
    'SELECT 1', 'ALTER TABLE local_auth_states ADD COLUMN report_stopped tinyint(1) NOT NULL DEFAULT 0');
PREPARE n9e_ddl FROM @n9e_ddl;
EXECUTE n9e_ddl;
DEALLOCATE PREPARE n9e_ddl;

SET @n9e_ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'local_auth_states' AND column_name = 'report_username'),
    'SELECT 1', 'ALTER TABLE local_auth_states ADD COLUMN report_username varchar(191) NOT NULL DEFAULT ''''');
PREPARE n9e_ddl FROM @n9e_ddl;
EXECUTE n9e_ddl;
DEALLOCATE PREPARE n9e_ddl;

SET @n9e_ddl = IF(EXISTS(SELECT 1 FROM information_schema.statistics
    WHERE table_schema = DATABASE() AND table_name = 'configs' AND index_name = 'uniq_configs_password_policy'),
    'SELECT 1', 'CREATE UNIQUE INDEX uniq_configs_password_policy ON configs (password_policy_slot)');
PREPARE n9e_ddl FROM @n9e_ddl;
EXECUTE n9e_ddl;
DEALLOCATE PREPARE n9e_ddl;
