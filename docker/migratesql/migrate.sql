/* v7.0.0-beta.3 */
CREATE TABLE `builtin_metrics` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT 'unique identifier',
    `collector` varchar(191) NOT NULL COMMENT 'type of collector',
    `typ` varchar(191) NOT NULL COMMENT 'type of metric',
    `name` varchar(191) NOT NULL COMMENT 'name of metric',
    `unit` varchar(191) NOT NULL COMMENT 'unit of metric',
    `lang` varchar(191) NOT NULL DEFAULT '' COMMENT 'language of metric',
    `note` varchar(4096) NOT NULL COMMENT 'description of metric in Chinese',
    `expression` varchar(4096) NOT NULL COMMENT 'expression of metric',
    `created_at` bigint NOT NULL DEFAULT 0 COMMENT 'create time',
    `created_by` varchar(191) NOT NULL DEFAULT '' COMMENT 'creator',
    `updated_at` bigint NOT NULL DEFAULT 0 COMMENT 'update time',
    `updated_by` varchar(191) NOT NULL DEFAULT '' COMMENT 'updater',
    PRIMARY KEY (`id`),
    INDEX `idx_collector` (`collector`),
    INDEX `idx_typ` (`typ`),
    INDEX `idx_name` (`name`),
    INDEX `idx_lang` (`lang`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE `metric_filter` (
  `id` bigint NOT NULL AUTO_INCREMENT COMMENT 'unique identifier',
  `name` varchar(191) NOT NULL COMMENT 'name of metric filter',
  `configs` varchar(4096) NOT NULL COMMENT 'configuration of metric filter',
  `groups_perm` text,
  `create_at` bigint NOT NULL DEFAULT '0' COMMENT 'create time',
  `create_by` varchar(191) NOT NULL DEFAULT '' COMMENT 'creator',
  `update_at` bigint NOT NULL DEFAULT '0' COMMENT 'update time',
  `update_by` varchar(191) NOT NULL DEFAULT '' COMMENT 'updater',
  PRIMARY KEY (`id`),
  KEY `idx_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;


CREATE TABLE `board_busigroup` (
  `busi_group_id` bigint(20) NOT NULL DEFAULT '0' COMMENT 'busi group id',
  `board_id` bigint(20) NOT NULL DEFAULT '0' COMMENT 'board id',
  PRIMARY KEY (`busi_group_id`, `board_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

/* v7.0.0-beta.6 */
CREATE TABLE `builtin_components` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '''unique identifier''',
  `ident` varchar(191) NOT NULL COMMENT '''identifier of component''',
  `logo` varchar(191) NOT NULL COMMENT '''logo of component''',
  `readme` text NOT NULL COMMENT '''readme of component''',
  `created_at` bigint(20) NOT NULL DEFAULT 0 COMMENT '''create time''',
  `created_by` varchar(191) NOT NULL DEFAULT '' COMMENT '''creator''',
  `updated_at` bigint(20) NOT NULL DEFAULT 0 COMMENT '''update time''',
  `updated_by` varchar(191) NOT NULL DEFAULT '' COMMENT '''updater''',
  PRIMARY KEY (`id`),
  KEY `idx_ident` (`ident`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE `builtin_payloads` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '''unique identifier''',
  `uuid` bigint(20) NOT NULL COMMENT '''uuid of payload''',
  `type` varchar(191) NOT NULL COMMENT '''type of payload''',
  `component` varchar(191) NOT NULL COMMENT '''component of payload''',
  `cate` varchar(191) NOT NULL COMMENT '''category of payload''',
  `name` varchar(191) NOT NULL COMMENT '''name of payload''',
  `tags` varchar(191) NOT NULL DEFAULT '' COMMENT '''tags of payload''',
  `content` longtext NOT NULL COMMENT '''content of payload''',
  `created_at` bigint(20) NOT NULL DEFAULT 0 COMMENT '''create time''',
  `created_by` varchar(191) NOT NULL DEFAULT '' COMMENT '''creator''',
  `updated_at` bigint(20) NOT NULL DEFAULT 0 COMMENT '''update time''',
  `updated_by` varchar(191) NOT NULL DEFAULT '' COMMENT '''updater''',
  PRIMARY KEY (`id`),
  KEY `idx_component` (`component`),
  KEY `idx_name` (`name`),
  KEY `idx_cate` (`cate`),
  KEY `idx_uuid` (`uuid`),
  KEY `idx_type` (`type`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

/* v7.0.0-beta.7 */
ALTER TABLE users ADD COLUMN last_active_time BIGINT NOT NULL DEFAULT 0;

/* v7.0.0-beta.13 */
ALTER TABLE recording_rule ADD COLUMN cron_pattern VARCHAR(255) DEFAULT '' COMMENT 'cron pattern';

/* v7.0.0-beta.14 */
ALTER TABLE alert_cur_event ADD COLUMN original_tags TEXT COMMENT 'labels key=val,,k2=v2';
ALTER TABLE alert_his_event ADD COLUMN original_tags TEXT COMMENT 'labels key=val,,k2=v2';

/* v7.1.0 */
ALTER TABLE target ADD COLUMN os VARCHAR(31) DEFAULT '' COMMENT 'os type';

/* v7.2.0 */
CREATE TABLE notification_record (
    `id` BIGINT PRIMARY KEY AUTO_INCREMENT,
    `event_id` BIGINT NOT NULL,
    `sub_id` BIGINT NOT NULL,
    `channel` VARCHAR(255) NOT NULL,
    `status` TINYINT NOT NULL DEFAULT 0,
    `target` VARCHAR(1024) NOT NULL,
    `details` VARCHAR(2048),
    `created_at` BIGINT NOT NULL,
    INDEX idx_evt (event_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;


/* v7.3.0 2024-08-26 */
ALTER TABLE `target` ADD COLUMN `host_tags` TEXT COMMENT 'global labels set in conf file';

/* v7.3.4 2024-08-28 */
ALTER TABLE `builtin_payloads` ADD COLUMN `component_id` bigint(20) NOT NULL DEFAULT 0 COMMENT 'component_id';

/* v7.4.0 2024-09-20 */
CREATE TABLE `target_busi_group` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `target_ident` varchar(191) NOT NULL,
  `group_id` bigint NOT NULL,
  `update_at` bigint NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_target_group` (`target_ident`,`group_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

/* v7.7.0 2024-11-13 */
ALTER TABLE `recording_rule` ADD COLUMN `datasource_queries` TEXT;
ALTER TABLE `alert_rule` ADD COLUMN `datasource_queries` TEXT;

/* v7.7.2 2024-12-02 */
ALTER TABLE alert_subscribe MODIFY COLUMN rule_ids varchar(1024);
ALTER TABLE alert_subscribe MODIFY COLUMN busi_groups varchar(4096);

/* v8.0.0-beta.1 2024-12-13 */
ALTER TABLE `alert_rule` ADD COLUMN `cron_pattern` VARCHAR(64);
ALTER TABLE `builtin_components` MODIFY COLUMN `logo` mediumtext COMMENT '''logo of component''';

/* v8.0.0-beta.2 2024-12-26 */
ALTER TABLE `es_index_pattern` ADD COLUMN `cross_cluster_enabled` int not null default 0;

/* v8.0.0-beta.3 2025-01-03 */
ALTER TABLE `builtin_components` ADD COLUMN `disabled` INT NOT NULL DEFAULT 0 COMMENT 'is disabled or not';
        
CREATE TABLE `dash_annotation` (
    `id` bigint unsigned not null auto_increment,
    `dashboard_id` bigint not null comment 'dashboard id',
    `panel_id` varchar(191) not null comment 'panel id',
    `tags` text comment 'tags array json string',
    `description` text comment 'annotation description',
    `config` text comment 'annotation config',
    `time_start` bigint not null default 0 comment 'start timestamp',
    `time_end` bigint not null default 0 comment 'end timestamp',
    `create_at` bigint not null default 0 comment 'create time',
    `create_by` varchar(64) not null default '' comment 'creator',
    `update_at` bigint not null default 0 comment 'update time',
    `update_by` varchar(64) not null default '' comment 'updater',
    PRIMARY KEY (`id`),
    KEY `idx_dashboard_id` (`dashboard_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

/* v8.0.0-beta.5 2025-02-05 */
CREATE TABLE `user_token` (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `username` varchar(255) NOT NULL DEFAULT '',
    `token_name` varchar(255) NOT NULL DEFAULT '',
    `token` varchar(255) NOT NULL DEFAULT '',
    `create_at` bigint NOT NULL DEFAULT 0,
    `last_used` bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

/* v8.0.0-beta.7 2025-03-01 */
CREATE TABLE `notify_rule` (
    `id` bigint unsigned not null auto_increment,
    `name` varchar(255) not null,
    `description` text,
    `enable` tinyint(1) not null default 0,
    `user_group_ids` varchar(255) not null default '',
    `notify_configs` text,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE `notify_channel` (
    `id` bigint unsigned not null auto_increment,
    `name` varchar(255) not null,
    `ident` varchar(255) not null,
    `description` text, 
    `enable` tinyint(1) not null default 0,
    `param_config` text,
    `request_type` varchar(50) not null,
    `request_config` text,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE `message_template` (
    `id` bigint unsigned not null auto_increment,
    `name` varchar(64) not null,
    `ident` varchar(64) not null,
    `content` text,
    `user_group_ids` varchar(64),
    `notify_channel_ident` varchar(64) not null default '',
    `private` int not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

ALTER TABLE `alert_rule` ADD COLUMN `notify_rule_ids` varchar(1024) DEFAULT '';
ALTER TABLE `alert_rule` ADD COLUMN `notify_version` int DEFAULT 0;

ALTER TABLE `alert_subscribe` ADD COLUMN `notify_rule_ids` varchar(1024) DEFAULT '';
ALTER TABLE `alert_subscribe` ADD COLUMN `notify_version` int DEFAULT 0;

ALTER TABLE `notification_record` ADD COLUMN `notify_rule_id` BIGINT NOT NULL DEFAULT 0;


/* v8.0.0-beta.9 2025-03-17 */
ALTER TABLE `message_template` ADD COLUMN `weight` int not null default 0;
ALTER TABLE `notify_channel` ADD COLUMN `weight` int not null default 0;

/* v8.0.0-beta.11 2025-04-10 */
ALTER TABLE `es_index_pattern` ADD COLUMN `note` varchar(1024) not null default '';
ALTER TABLE `datasource` ADD COLUMN `identifier` varchar(255) not null default '';

/* v8.0.0-beta.11 2025-05-15 */
ALTER TABLE `notify_rule` ADD COLUMN `pipeline_configs` text;

CREATE TABLE `event_pipeline` (
    `id` bigint unsigned not null auto_increment,
    `name` varchar(128) not null,
    `team_ids` text,
    `description` varchar(255) not null default '',
    `filter_enable` tinyint(1) not null default 0,
    `attr_filters` text,
    `processor_configs` text,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

/* v8.0.0 2025-05-15 */
CREATE TABLE `embedded_product` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `name` varchar(255) DEFAULT NULL,
    `url` varchar(255) DEFAULT NULL,
    `is_private` boolean DEFAULT NULL,
    `hide` boolean not null default false,
    `team_ids` varchar(255),
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    `weight` int not null default 0,
    PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

/* v8.0.0 2025-05-29 */
CREATE TABLE `source_token` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `source_type` varchar(64) NOT NULL DEFAULT '' COMMENT 'source type',
    `source_id` varchar(255) NOT NULL DEFAULT '' COMMENT 'source identifier',
    `token` varchar(255) NOT NULL DEFAULT '' COMMENT 'access token',
    `expire_at` bigint NOT NULL DEFAULT 0 COMMENT 'expire timestamp',
    `create_at` bigint NOT NULL DEFAULT 0 COMMENT 'create timestamp',
    `create_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'creator',
    PRIMARY KEY (`id`),
    KEY `idx_source_type_id_token` (`source_type`, `source_id`, `token`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;



/* v8.0.0-beta.12 2025-06-03 */
ALTER TABLE `alert_his_event` ADD COLUMN `notify_rule_ids` text COMMENT 'notify rule ids';
ALTER TABLE `alert_cur_event` ADD COLUMN `notify_rule_ids` text COMMENT 'notify rule ids';

/* v8.0.0-beta.13 */
-- 删除 builtin_metrics 表的 idx_collector_typ_name 唯一索引
DROP INDEX IF EXISTS `idx_collector_typ_name` ON `builtin_metrics`;

/* v8.0.0 2025-07-03 */
ALTER TABLE `builtin_metrics` ADD COLUMN `translation` TEXT COMMENT 'translation of metric' AFTER `lang`;

/* v8.4.0 2025-10-15 */
ALTER TABLE `notify_rule` ADD COLUMN `extra_config` text COMMENT 'extra config';

/* v8.4.1 2025-11-10 */
ALTER TABLE `alert_rule` ADD COLUMN `pipeline_configs` text COMMENT 'pipeline configs';

/* v8.4.2 2025-11-13 */
ALTER TABLE `board` ADD COLUMN `note` varchar(1024) not null default '' comment 'note';
ALTER TABLE `builtin_payloads` ADD COLUMN `note` varchar(1024) not null default '' comment 'note of payload';

/* v9 2026-01-09 */
ALTER TABLE `event_pipeline` ADD COLUMN `typ` varchar(128) NOT NULL DEFAULT '' COMMENT 'pipeline type: builtin, user-defined';
ALTER TABLE `event_pipeline` ADD COLUMN `use_case` varchar(128) NOT NULL DEFAULT '' COMMENT 'use case: metric_explorer, event_summary, event_pipeline';
ALTER TABLE `event_pipeline` ADD COLUMN `trigger_mode` varchar(128) NOT NULL DEFAULT 'event' COMMENT 'trigger mode: event, api, cron';
ALTER TABLE `event_pipeline` ADD COLUMN `disabled` tinyint(1) NOT NULL DEFAULT 0 COMMENT 'disabled flag';
ALTER TABLE `event_pipeline` ADD COLUMN `nodes` text COMMENT 'workflow nodes (JSON)';
ALTER TABLE `event_pipeline` ADD COLUMN `connections` text COMMENT 'node connections (JSON)';
ALTER TABLE `event_pipeline` ADD COLUMN `input_variables` text COMMENT 'input variables (JSON)';
ALTER TABLE `event_pipeline` ADD COLUMN `label_filters` text COMMENT 'label filters (JSON)';

CREATE TABLE `event_pipeline_execution` (
    `id` varchar(36) NOT NULL COMMENT 'execution id',
    `pipeline_id` bigint NOT NULL COMMENT 'pipeline id',
    `pipeline_name` varchar(128) DEFAULT '' COMMENT 'pipeline name snapshot',
    `event_id` bigint DEFAULT 0 COMMENT 'related alert event id',
    `mode` varchar(16) NOT NULL DEFAULT 'event' COMMENT 'trigger mode: event/api/cron',
    `status` varchar(16) NOT NULL DEFAULT 'running' COMMENT 'status: running/success/failed',
    `node_results` mediumtext COMMENT 'node execution results (JSON)',
    `error_message` varchar(1024) DEFAULT '' COMMENT 'error message',
    `error_node` varchar(36) DEFAULT '' COMMENT 'error node id',
    `created_at` bigint NOT NULL DEFAULT 0 COMMENT 'start timestamp',
    `finished_at` bigint DEFAULT 0 COMMENT 'finish timestamp',
    `duration_ms` bigint DEFAULT 0 COMMENT 'duration in milliseconds',
    `trigger_by` varchar(64) DEFAULT '' COMMENT 'trigger by',
    `inputs_snapshot` text COMMENT 'inputs snapshot',
    PRIMARY KEY (`id`),
    KEY `idx_pipeline_id` (`pipeline_id`),
    KEY `idx_event_id` (`event_id`),
    KEY `idx_mode` (`mode`),
    KEY `idx_status` (`status`),
    KEY `idx_created_at` (`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='event pipeline execution records';

/* v8.5.0 builtin_metrics new fields */
ALTER TABLE `builtin_metrics` ADD COLUMN `expression_type` varchar(32) NOT NULL DEFAULT 'promql' COMMENT 'expression type: metric_name or promql';
ALTER TABLE `builtin_metrics` ADD COLUMN `metric_type` varchar(191) NOT NULL DEFAULT '' COMMENT 'metric type like counter/gauge';
ALTER TABLE `builtin_metrics` ADD COLUMN `extra_fields` text COMMENT 'custom extra fields';

/* v9 2026-01-16 saved_view */
CREATE TABLE `saved_view` (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `name` varchar(255) NOT NULL COMMENT 'view name',
    `page` varchar(64) NOT NULL COMMENT 'page identifier',
    `filter` text COMMENT 'filter config (JSON)',
    `public_cate` int NOT NULL DEFAULT 0 COMMENT 'public category: 0-self, 1-team, 2-all',
    `gids` text COMMENT 'team group ids (JSON)',
    `create_at` bigint NOT NULL DEFAULT 0 COMMENT 'create timestamp',
    `create_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'creator',
    `update_at` bigint NOT NULL DEFAULT 0 COMMENT 'update timestamp',
    `update_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'updater',
    PRIMARY KEY (`id`),
    KEY `idx_page` (`page`),
    KEY `idx_create_by` (`create_by`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='saved views for pages';

CREATE TABLE `user_view_favorite` (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `view_id` bigint NOT NULL COMMENT 'saved view id',
    `user_id` bigint NOT NULL COMMENT 'user id',
    `create_at` bigint NOT NULL DEFAULT 0 COMMENT 'create timestamp',
    PRIMARY KEY (`id`),
    KEY `idx_view_id` (`view_id`),
    KEY `idx_user_id` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='user favorite views';

/* v9 2026-01-20 datasource weight */
ALTER TABLE `datasource` ADD COLUMN `weight` int not null default 0 COMMENT 'weight for sorting';

/* v9 2026-01-20 alert_rule time_zone support */
ALTER TABLE `alert_rule` ADD COLUMN `time_zone` varchar(64) not null default '';

/* v9 2026-04-08 embedded_product weight for sorting */
ALTER TABLE `embedded_product` ADD COLUMN `weight` int not null default 0;

/* v9 2026-04-17 embedded_product hide flag */
ALTER TABLE `embedded_product` ADD COLUMN `hide` boolean not null default false;

/* v9 2026-04-20 event_pipeline group_id */
ALTER TABLE `event_pipeline` ADD COLUMN `group_id` bigint NOT NULL DEFAULT 0 COMMENT 'busi group id';

/* v9 2026-04-20 AI agent: llm config / agent / skill */
CREATE TABLE `ai_llm_config` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `name` varchar(255) NOT NULL DEFAULT '' COMMENT 'config name',
    `description` varchar(1024) NOT NULL DEFAULT '' COMMENT 'description',
    `api_type` varchar(64) NOT NULL DEFAULT '' COMMENT 'api type, e.g. openai',
    `api_url` varchar(1024) NOT NULL DEFAULT '' COMMENT 'api base url',
    `api_key` varchar(1024) NOT NULL DEFAULT '' COMMENT 'api key',
    `model` varchar(255) NOT NULL DEFAULT '' COMMENT 'model name',
    `extra_config` text COMMENT 'extra config (JSON)',
    `enabled` tinyint(1) NOT NULL DEFAULT 0 COMMENT 'enabled flag',
    `is_default` tinyint(1) NOT NULL DEFAULT 0 COMMENT 'default llm config flag',
    `created_at` bigint NOT NULL DEFAULT 0 COMMENT 'create time',
    `created_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'creator',
    `updated_at` bigint NOT NULL DEFAULT 0 COMMENT 'update time',
    `updated_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'updater',
    PRIMARY KEY (`id`),
    KEY `idx_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='ai llm configs';

CREATE TABLE `ai_agent` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `name` varchar(255) NOT NULL DEFAULT '' COMMENT 'agent name',
    `description` varchar(1024) NOT NULL DEFAULT '' COMMENT 'description',
    `use_case` varchar(64) NOT NULL DEFAULT '' COMMENT 'use case, e.g. chat',
    `llm_config_id` bigint NOT NULL DEFAULT 0 COMMENT 'bound ai_llm_config id',
    `skill_ids` text COMMENT 'bound skill ids (JSON)',
    `mcp_server_ids` text COMMENT 'bound mcp server ids (JSON)',
    `enabled` tinyint(1) NOT NULL DEFAULT 0 COMMENT 'enabled flag',
    `created_at` bigint NOT NULL DEFAULT 0 COMMENT 'create time',
    `created_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'creator',
    `updated_at` bigint NOT NULL DEFAULT 0 COMMENT 'update time',
    `updated_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'updater',
    PRIMARY KEY (`id`),
    KEY `idx_name` (`name`),
    KEY `idx_use_case` (`use_case`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='ai agents';

CREATE TABLE `ai_skill` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `name` varchar(255) NOT NULL DEFAULT '' COMMENT 'skill name',
    `description` varchar(4096) COMMENT 'description',
    `instructions` text COMMENT 'skill instructions (SKILL.md body)',
    `license` varchar(255) COMMENT 'license',
    `compatibility` varchar(255) COMMENT 'compatibility',
    `metadata` text COMMENT 'metadata (JSON)',
    `allowed_tools` varchar(4096) COMMENT 'allowed tools',
    `enabled` tinyint(1) NOT NULL DEFAULT 0 COMMENT 'enabled flag',
    `created_at` bigint NOT NULL DEFAULT 0 COMMENT 'create time',
    `created_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'creator',
    `updated_at` bigint NOT NULL DEFAULT 0 COMMENT 'update time',
    `updated_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'updater',
    PRIMARY KEY (`id`),
    KEY `idx_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='ai skills';

ALTER TABLE `ai_skill` ADD COLUMN `source_type` varchar(16) NOT NULL DEFAULT 'local' COMMENT 'skill source type: local/git' AFTER `enabled`;
ALTER TABLE `ai_skill` ADD COLUMN `git_info` text COMMENT 'git source info (JSON)' AFTER `source_type`;
ALTER TABLE `ai_skill` ADD COLUMN `user_group_ids` text COMMENT 'authorized team ids (JSON array)' AFTER `enabled`;
ALTER TABLE `ai_skill` ADD COLUMN `private` int NOT NULL DEFAULT 0 COMMENT 'auth scope: 0-public 1-private' AFTER `user_group_ids`;

/* v9 2026-04-23 AI skill files */
CREATE TABLE `ai_skill_file` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `skill_id` bigint NOT NULL DEFAULT 0 COMMENT 'ai_skill id',
    `name` varchar(255) NOT NULL DEFAULT '' COMMENT 'file name',
    `content` mediumtext COMMENT 'file content',
    `size` bigint NOT NULL DEFAULT 0 COMMENT 'content size in bytes',
    `created_at` bigint NOT NULL DEFAULT 0 COMMENT 'create time',
    `created_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'creator',
    `updated_at` bigint NOT NULL DEFAULT 0 COMMENT 'update time',
    `updated_by` varchar(64) NOT NULL DEFAULT '' COMMENT 'updater',
    PRIMARY KEY (`id`),
    KEY `idx_skill_id` (`skill_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='ai skill files';

/* v9 2026-04-29 AI assistant chat history */
CREATE TABLE `ai_assistant_chat` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `chat_id` varchar(255) NOT NULL COMMENT 'chat id',
    `user_id` bigint NOT NULL DEFAULT 0 COMMENT 'user id',
    `updated_at` bigint NOT NULL DEFAULT 0 COMMENT 'update time',
    `data` text COMMENT 'gzip+base64 encoded chat meta (JSON)',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_chat_id` (`chat_id`),
    KEY `idx_ac_user_id` (`user_id`),
    KEY `idx_ac_updated_at` (`updated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='ai assistant chats';

CREATE TABLE `ai_assistant_message` (
    `id` bigint unsigned NOT NULL AUTO_INCREMENT,
    `chat_id` varchar(255) NOT NULL COMMENT 'chat id',
    `seq_id` bigint NOT NULL DEFAULT 0 COMMENT 'message seq id within chat',
    `data` mediumtext COMMENT 'gzip+base64 encoded message (JSON)',
    `extra` mediumtext COMMENT 'gzip+base64 encoded extra (JSON)',
    `status` int NOT NULL DEFAULT 0 COMMENT 'message status',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uk_chat_seq` (`chat_id`, `seq_id`),
    KEY `idx_am_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='ai assistant messages';

/* v9 2026-06-25 es_index_pattern weight for sorting */
ALTER TABLE `es_index_pattern` ADD COLUMN `weight` int not null default 0;

/* v9 2026-07-06 message_template lang for i18n */
ALTER TABLE `message_template` ADD COLUMN `lang` varchar(32) not null default '';

/* v9 2026-07-10 alert_mute mute_type for notify-only mute */
ALTER TABLE `alert_mute` ADD COLUMN `mute_type` int not null default 0 comment '0-mute event and notify,1-mute notify only';

/* v9 2026-07-20 alert_his_event composite index for history query (large table: consider gh-ost/pt-osc) */
ALTER TABLE `alert_his_event` ADD KEY `idx_group_last_eval_time` (`group_id`, `last_eval_time`);

/* v9 2026-08-01 widen ai_llm_config/ai_agent description to text. Databases created by
   AutoMigrate instead of this file hold these columns as longtext, and narrowing them to
   varchar breaks on over-long descriptions (MySQL 1406, or silent truncation on
   PostgreSQL). TEXT cannot carry a literal default value, hence no NOT NULL DEFAULT. */
ALTER TABLE `ai_llm_config` MODIFY `description` text COMMENT 'description';
ALTER TABLE `ai_agent` MODIFY `description` text COMMENT 'description';

/* v9 2026-08-05 notification_record indexes for notify-rule event query and daily cleanup.
   idx_nr_rule_created_evt 覆盖「按通知规则 + 时间窗取通知过的事件 id」，event_id 在末位使其不回表；
   idx_nr_created_at 服务按保留期清理的范围删除。
   通常不需要手工执行：程序启动时会按数据库方言在线创建这两个索引（MySQL 用 LOCK=NONE，
   PostgreSQL 用 CREATE INDEX CONCURRENTLY），并带存在性判断，重复启动不会报错。
   仅在需要提前手工建好、或自动创建因不支持在线 DDL 而失败时才执行下面两条；
   通知记录是持续写入的大表，若下面的 LOCK=NONE 报错，请改用 gh-ost / pt-online-schema-change，
   不要去掉 LOCK=NONE 直接执行——那会在整个建索引期间阻塞该表写入 */
ALTER TABLE `notification_record` ADD KEY `idx_nr_rule_created_evt` (`notify_rule_id`, `created_at`, `event_id`), ALGORITHM=INPLACE, LOCK=NONE;
ALTER TABLE `notification_record` ADD KEY `idx_nr_created_at` (`created_at`), ALGORITHM=INPLACE, LOCK=NONE;

/* v9 2026-08-18 source_token note: 仪表盘匿名分享链接的备注，便于在管理列表里
   分辨每条链接的用途与去向 */
ALTER TABLE `source_token` ADD COLUMN `note` varchar(255) NOT NULL DEFAULT '' COMMENT 'note';

/* v9 2026-08-19 source_token token 索引：分享通道按 token 反查（source_type + token），
   已有的 idx_source_type_id_token 跳过了中间列 source_id 用不上，会退化成扫全部
   source_type='board' 的行。该查询在鉴权之前、每个带 __token 的请求都要打一次 */
ALTER TABLE `source_token` ADD KEY `idx_source_token_token` (`token`);

/* v9 2026-09-08 users disabled: 账号禁用状态，0 正常 1 已禁用。转岗/休假期间冻结账号，
   禁止登录与接口访问，回来后置 0 即可恢复，角色、团队、业务组权限都不受影响。
   列类型取 int 而非 tinyint，MySQL 与 PostgreSQL 的列定义才一致；本文件是 MySQL 语法，
   PostgreSQL 请执行：ALTER TABLE users ADD COLUMN disabled int NOT NULL DEFAULT 0;
   通常不需要手工执行，程序启动时的 AutoMigrate 会补上这一列 */
ALTER TABLE `users` ADD COLUMN `disabled` int NOT NULL DEFAULT 0 COMMENT '0:enabled 1:disabled';

-- Archive management: isolated records, immutable versions, private files and edit leases.

CREATE TABLE IF NOT EXISTS archive_record (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  category varchar(24) NOT NULL,
  title varchar(255) NOT NULL,
  state varchar(16) NOT NULL,
  metadata LONGTEXT,
  department varchar(255),
  location varchar(255),
  person varchar(255),
  result varchar(24),
  level varchar(8),
  start_at varchar(40),
  primary_document_id BIGINT,
  revision BIGINT NOT NULL DEFAULT 1,
  deleted BOOLEAN NOT NULL DEFAULT false,
  create_at BIGINT,
  create_by BIGINT,
  create_name varchar(255),
  update_at BIGINT,
  update_by BIGINT,
  update_name varchar(255),
  KEY idx_archive_record_deleted (deleted),
  KEY idx_archive_record_state (state),
  KEY idx_archive_category_updated (category,update_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_document (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  archive_id BIGINT NOT NULL,
  title varchar(255) NOT NULL,
  purpose varchar(24) NOT NULL,
  kind varchar(16) NOT NULL,
  source_document_id BIGINT,
  source_version_id BIGINT,
  current_version_id BIGINT,
  deleted BOOLEAN NOT NULL DEFAULT false,
  create_at BIGINT,
  create_by BIGINT,
  update_at BIGINT,
  KEY idx_archive_document_archive_id (archive_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_document_version (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  document_id BIGINT NOT NULL,
  sequence BIGINT NOT NULL,
  blob_id BIGINT,
  body LONGTEXT,
  asset_ids LONGTEXT,
  has_content BOOLEAN NOT NULL DEFAULT false,
  size BIGINT,
  description varchar(1000),
  create_at BIGINT,
  create_by BIGINT,
  create_name varchar(255),
  UNIQUE KEY idx_archive_document_seq (document_id,sequence)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_version (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  archive_id BIGINT NOT NULL,
  sequence BIGINT NOT NULL,
  snapshot LONGTEXT,
  action varchar(32) NOT NULL,
  create_at BIGINT,
  create_by BIGINT,
  create_name varchar(255),
  UNIQUE KEY idx_archive_version_seq (archive_id,sequence)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_blob (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  archive_id BIGINT NOT NULL,
  document_id BIGINT,
  storage_key varchar(64) NOT NULL,
  name varchar(255) NOT NULL,
  content_type varchar(100) NOT NULL,
  kind varchar(16) NOT NULL,
  size BIGINT,
  sha256 varchar(64) NOT NULL,
  create_at BIGINT,
  create_by BIGINT,
  asset BOOLEAN NOT NULL DEFAULT false,
  staged BOOLEAN NOT NULL DEFAULT false,
  KEY idx_archive_blob_staged (staged),
  CONSTRAINT uni_archive_blob_storage_key UNIQUE (storage_key),
  KEY idx_archive_blob_document_id (document_id),
  KEY idx_archive_blob_archive_id (archive_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_edit_lease (
  document_id BIGINT PRIMARY KEY,
  session_id varchar(64) NOT NULL,
  epoch BIGINT NOT NULL DEFAULT 0,
  owner_id BIGINT,
  owner_name varchar(255),
  expires_at BIGINT,
  base_version_id BIGINT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_draft (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  document_id BIGINT NOT NULL,
  owner_id BIGINT NOT NULL,
  base_version_id BIGINT,
  body LONGTEXT,
  mode varchar(16),
  markdown LONGTEXT,
  update_at BIGINT,
  UNIQUE KEY idx_archive_draft_owner (document_id,owner_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_log (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  archive_id BIGINT NOT NULL,
  document_id BIGINT,
  action varchar(32) NOT NULL,
  detail LONGTEXT,
  actor_id BIGINT,
  actor_username varchar(64),
  actor_name varchar(255),
  create_at BIGINT,
  KEY idx_archive_log_created (archive_id,create_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_bookmark (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  document_id BIGINT NOT NULL,
  owner_id BIGINT NOT NULL,
  version_id BIGINT,
  position LONGTEXT,
  update_at BIGINT,
  UNIQUE KEY idx_archive_bookmark_owner (document_id,owner_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS archive_export (
  id varchar(64) PRIMARY KEY,
  archive_id BIGINT NOT NULL,
  archive_version_id BIGINT,
  document_id BIGINT,
  document_version_id BIGINT,
  format varchar(16),
  state varchar(16) NOT NULL,
  error TEXT,
  storage_key varchar(100),
  file_name varchar(255),
  create_at BIGINT,
  create_by BIGINT,
  update_at BIGINT,
  KEY idx_archive_export_state (state),
  KEY idx_archive_export_archive_id (archive_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- CMDB inventory schema. Uses the configured center database; contains no asset data.

CREATE TABLE IF NOT EXISTS `cmdb_room` (
    `id` varchar(36) PRIMARY KEY,
    `name` varchar(160),
    UNIQUE KEY `idx_cmdb_room_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `cmdb_rack` (
    `id` varchar(36) PRIMARY KEY,
    `room_id` varchar(36),
    `name` varchar(160),
    `units` bigint,
    `version` bigint,
    UNIQUE KEY `rack_name` (`room_id`, `name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `cmdb_device` (
    `id` varchar(36) PRIMARY KEY,
    `serial` varchar(240),
    `rack_id` varchar(36),
    `start` bigint,
    `end` bigint,
    `version` bigint,
    `deleted` boolean,
    `payload` longtext,
    `updated_at` datetime(3),
    UNIQUE KEY `idx_cmdb_device_serial` (`serial`),
    KEY `idx_cmdb_device_rack_id` (`rack_id`),
    KEY `idx_cmdb_device_deleted` (`deleted`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `cmdb_device_disk` (
    `id` bigint unsigned AUTO_INCREMENT PRIMARY KEY,
    `asset_id` varchar(36),
    `position` bigint,
    `model` varchar(240),
    `description` text,
    `count` bigint,
    KEY `idx_cmdb_device_disk_asset_id` (`asset_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `cmdb_change` (
    `id` bigint unsigned AUTO_INCREMENT PRIMARY KEY,
    `asset_id` varchar(36),
    `user_id` bigint,
    `action` varchar(40),
    `before` longtext,
    `after` longtext,
    `created_at` datetime(3),
    KEY `idx_cmdb_change_asset_id` (`asset_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `cmdb_access` (
    `user_id` bigint PRIMARY KEY,
    `read` boolean,
    `create` boolean,
    `edit` boolean,
    `delete` boolean,
    `import` boolean,
    `export` boolean
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `cmdb_write_lock` (
    `id` bigint PRIMARY KEY,
    `revision` bigint
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

INSERT IGNORE INTO `cmdb_write_lock` (`id`, `revision`) VALUES (1, 0);

-- SNMP collection management schema. Contains no credentials or runtime data.

CREATE TABLE IF NOT EXISTS `monitor_collector` (`id` varchar(36),`name` varchar(128),`agent_ident` varchar(191),`datasource_id` bigint,`networks` LONGTEXT,`ports` LONGTEXT,`token_hash` varchar(64),`previous_token_hash` varchar(64),`previous_token_until` bigint,`writer_user` varchar(191),`enabled` boolean,`record_version` bigint,`desired_version` varchar(64),`last_served_version` varchar(64),`last_client_version` varchar(64),`last_fetched_at` bigint,`client_seen_at` bigint,PRIMARY KEY (`id`),CONSTRAINT `uni_monitor_collector_writer_user` UNIQUE (`writer_user`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_collector_group` (`collector_id` varchar(36),`group_id` bigint,PRIMARY KEY (`collector_id`,`group_id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_credential` (`id` varchar(36),`name` varchar(128),`group_id` bigint,`kind` varchar(32),`ciphertext` LONGTEXT,`key_id` varchar(64),`record_version` bigint,`updated_at` bigint,PRIMARY KEY (`id`),INDEX `idx_monitor_credential_group_id` (`group_id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_device` (`id` varchar(36),`name` varchar(128),`ident` varchar(191),`address` varchar(45),`port` bigint,`protocol` varchar(32),`group_id` bigint,`collector_id` varchar(36),`credential_id` varchar(36),`profile_state` LONGTEXT,`parameters` LONGTEXT,`notify` LONGTEXT,`template_version_id` varchar(64),`interval_seconds` bigint,`timeout_seconds` bigint,`retries` bigint,`labels` LONGTEXT,`cmdb_id` varchar(36),`enabled` boolean,`deleted` boolean,`record_version` bigint,`desired_revision` varchar(64),`publication_version` varchar(64),`withdraw_version` varchar(64),`withdraw_at` bigint,`withdraw_interval_seconds` bigint,`last_received_at` bigint,`last_rejected_at` bigint,`last_clock_error_at` bigint,`created_at` bigint,`updated_at` bigint,`group_endpoint` varchar(64),`collector_endpoint` varchar(64),`request_key` varchar(64),`request_hash` varchar(64),PRIMARY KEY (`id`),INDEX `idx_monitor_device_deleted` (`deleted`),INDEX `idx_monitor_device_group_id` (`group_id`),INDEX `idx_monitor_device_collector_id` (`collector_id`),INDEX `idx_monitor_device_credential_id` (`credential_id`),CONSTRAINT `uni_monitor_device_ident` UNIQUE (`ident`),CONSTRAINT `uni_monitor_device_request_key` UNIQUE (`request_key`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_template_version` (`id` varchar(64),`template_key` varchar(64),`version` bigint,`name` varchar(128),`definition` LONGTEXT,`digest` varchar(64),PRIMARY KEY (`id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_publication` (`id` varchar(36),`collector_id` varchar(36),`version` varchar(64),`ciphertext` LONGTEXT,`key_id` varchar(64),`digest` varchar(64),`manifest` LONGTEXT,`reason` varchar(40),`created_by` bigint,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_monitor_publication_collector_id` (`collector_id`),CONSTRAINT `uni_monitor_publication_version` UNIQUE (`version`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_probe` (`id` varchar(36),`group_id` bigint,`collector_id` varchar(36),`created_by` bigint,`ciphertext` LONGTEXT,`key_id` varchar(64),`revision` varchar(64),`deadline` bigint,`created_at` bigint,`cleanup_version` varchar(64),`cleanup_at` bigint,`last_received_at` bigint,`state` varchar(32),`result` varchar(32),`kind` varchar(24),`fingerprint` varchar(64),PRIMARY KEY (`id`),INDEX `idx_monitor_probe_group_id` (`group_id`),INDEX `idx_monitor_probe_collector_id` (`collector_id`),INDEX `idx_monitor_probe_created_by` (`created_by`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS `monitor_audit` (`id` varchar(36),`actor_id` bigint,`group_id` bigint,`object_id` varchar(36),`action` varchar(40),`detail` LONGTEXT,`publication` varchar(64),`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_monitor_audit_group_id` (`group_id`),INDEX `idx_monitor_audit_object_id` (`object_id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- Template catalog: display metadata, categories and unpublished drafts.
CREATE TABLE IF NOT EXISTS `monitor_category` (`id` varchar(36),`parent_id` varchar(36),`name` varchar(128),`sort` bigint,`disabled` boolean,`record_version` bigint,INDEX `idx_monitor_category_parent_id` (`parent_id`),PRIMARY KEY (`id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
CREATE TABLE IF NOT EXISTS `monitor_catalog` (`component_id` bigint,`name` varchar(128),`logo` LONGTEXT,`category_id` varchar(36),`disabled` boolean,`deleted` boolean,`draft` LONGTEXT,`published_version_id` varchar(64),`record_version` bigint,INDEX `idx_monitor_catalog_category_id` (`category_id`),PRIMARY KEY (`component_id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- Reusable template icon materials.
CREATE TABLE IF NOT EXISTS `monitor_icon` (`id` varchar(64),`name` varchar(128),`mime` varchar(32),`data` LONGTEXT,`size` bigint,`created_at` bigint,PRIMARY KEY (`id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- External push lifecycle identity (run once on existing databases).
ALTER TABLE alert_cur_event ADD COLUMN dispatch_id varchar(36) NOT NULL DEFAULT '';
ALTER TABLE alert_cur_event ADD COLUMN incident_id varchar(36) NOT NULL DEFAULT '';
ALTER TABLE alert_cur_event ADD COLUMN incident_sequence bigint NOT NULL DEFAULT 0;
ALTER TABLE alert_his_event ADD COLUMN dispatch_id varchar(36) NOT NULL DEFAULT '';
ALTER TABLE alert_his_event ADD COLUMN incident_id varchar(36) NOT NULL DEFAULT '';
ALTER TABLE alert_his_event ADD COLUMN incident_sequence bigint NOT NULL DEFAULT 0;

-- Dedicated external push simulation ledger.
CREATE TABLE IF NOT EXISTS external_push_task (
    id bigint NOT NULL AUTO_INCREMENT PRIMARY KEY,
    dedupe_key varchar(64) NOT NULL,
    stream_key varchar(64) NOT NULL,
    destination varchar(128) NOT NULL,
    dispatch_id varchar(36) NOT NULL,
    incident_id varchar(36) NOT NULL,
    sequence bigint NOT NULL,
    kind varchar(16) NOT NULL,
    event_id bigint,
    notify_rule_id bigint,
    channel_id bigint,
    state varchar(32) NOT NULL,
    reason varchar(1024) NOT NULL,
    snapshot text NOT NULL,
    fingerprint varchar(64) NOT NULL,
    payload text NOT NULL,
    version bigint NOT NULL,
    attempts bigint NOT NULL,
    lease_token varchar(36) NOT NULL,
    lease_until bigint NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE UNIQUE INDEX ux_ep_task_dedupe ON external_push_task (dedupe_key);
CREATE INDEX idx_ep_task_stream ON external_push_task (stream_key);
CREATE INDEX idx_ep_task_state ON external_push_task (state);
CREATE TABLE IF NOT EXISTS external_push_stream (
    stream_key varchar(64) PRIMARY KEY,
    lease_token varchar(36) NOT NULL,
    lease_until bigint NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE TABLE IF NOT EXISTS external_push_attempt (
    id bigint NOT NULL AUTO_INCREMENT PRIMARY KEY,
    task_id bigint NOT NULL,
    number bigint NOT NULL,
    token varchar(36) NOT NULL,
    state varchar(32) NOT NULL,
    summary varchar(1024) NOT NULL,
    started_at bigint NOT NULL,
    finished_at bigint NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_ep_attempt_task ON external_push_attempt (task_id);
CREATE TABLE IF NOT EXISTS external_push_operation (
    id bigint NOT NULL AUTO_INCREMENT PRIMARY KEY,
    task_id bigint NOT NULL,
    actor varchar(128) NOT NULL,
    action varchar(64) NOT NULL,
    reason varchar(1024) NOT NULL,
    before_state varchar(32) NOT NULL,
    after_state varchar(32) NOT NULL,
    created_at bigint NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_ep_operation_task ON external_push_operation (task_id);

-- BEGIN OPS KNOWLEDGE SCHEMA
-- Operations case and knowledge schema. Generated by go run ./cmd/ops-schema.
CREATE TABLE IF NOT EXISTS `ops_case` (`id` bigint AUTO_INCREMENT,`group_id` bigint NOT NULL,`severity` bigint,`title` varchar(255) NOT NULL,`state` varchar(24) NOT NULL,`wait_reason` varchar(64) NOT NULL DEFAULT '',`owner_id` bigint NOT NULL DEFAULT 0,`target_ident` varchar(255) NOT NULL DEFAULT '',`datasource_id` bigint NOT NULL DEFAULT 0,`rule_id` bigint NOT NULL DEFAULT 0,`context` LONGTEXT,`knowledge_version_id` bigint NOT NULL DEFAULT 0,`plan_id` bigint NOT NULL DEFAULT 0,`revision` bigint NOT NULL DEFAULT 1,`generation` bigint NOT NULL DEFAULT 1,`close_type` varchar(40) NOT NULL DEFAULT '',`summary` text,`followup` text,`created_by` bigint,`created_at` bigint,`updated_at` bigint,`closed_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_case_group_state` (`group_id`,`state`),INDEX `idx_ops_case_owner_id` (`owner_id`),INDEX `idx_ops_case_created_at` (`created_at`));
CREATE TABLE IF NOT EXISTS `ops_episode` (`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`group_id` bigint NOT NULL,`incident_id` varchar(64) NOT NULL,`sequence` bigint,`recovered` boolean,`snapshot` LONGTEXT,`updated_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_episode_group_id` (`group_id`),INDEX `idx_ops_episode_case_id` (`case_id`),CONSTRAINT `uni_ops_episode_incident_id` UNIQUE (`incident_id`));
CREATE TABLE IF NOT EXISTS `ops_inbox` (`id` bigint AUTO_INCREMENT,`dispatch_id` varchar(64) NOT NULL,`incident_id` varchar(64) NOT NULL,`case_id` bigint NOT NULL,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_inbox_incident_id` (`incident_id`),INDEX `idx_ops_inbox_case_id` (`case_id`),CONSTRAINT `uni_ops_inbox_dispatch_id` UNIQUE (`dispatch_id`));
CREATE TABLE IF NOT EXISTS `ops_evidence` (`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`generation` bigint,`kind` varchar(40) NOT NULL,`source` varchar(255) NOT NULL,`status` varchar(24) NOT NULL,`observed_at` bigint,`window_start` bigint,`window_end` bigint,`collected_at` bigint,`payload` LONGTEXT,`sha256` varchar(64) NOT NULL,`created_by` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_evidence_case_id` (`case_id`));
CREATE TABLE IF NOT EXISTS `ops_step` (`plan_id` bigint NOT NULL DEFAULT 0,`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`generation` bigint,`version_id` bigint,`step_key` varchar(64) NOT NULL,`state` varchar(24) NOT NULL,`evidence_ids` LONGTEXT,`note` text,`created_by` bigint,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_step_case_id` (`case_id`));
CREATE TABLE IF NOT EXISTS `ops_audit` (`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`actor_id` bigint,`action` varchar(64) NOT NULL,`detail` LONGTEXT,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_audit_case_id` (`case_id`));
CREATE TABLE IF NOT EXISTS `ops_action` (`plan_id` bigint NOT NULL DEFAULT 0,`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`generation` bigint,`version_id` bigint,`kind` varchar(32) NOT NULL,`state` varchar(24) NOT NULL,`operation_key` varchar(64) NOT NULL,`baseline` varchar(64) NOT NULL,`payload` LONGTEXT,`result` LONGTEXT,`proposed_by` bigint,`approved_by` bigint,`expires_at` bigint,`created_at` bigint,`updated_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_action_case_id` (`case_id`),INDEX `idx_ops_action_state` (`state`),CONSTRAINT `uni_ops_action_operation_key` UNIQUE (`operation_key`));
CREATE TABLE IF NOT EXISTS `ops_verification` (`plan_id` bigint NOT NULL DEFAULT 0,`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`generation` bigint,`version_id` bigint,`check_key` varchar(64) NOT NULL,`state` varchar(24) NOT NULL,`reason` text,`evidence_ids` LONGTEXT,`confirmed_by` bigint,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_verification_case_id` (`case_id`));
CREATE TABLE IF NOT EXISTS `ops_run` (`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`active_case_id` bigint,`user_id` bigint,`state` varchar(24) NOT NULL,`fence` bigint NOT NULL DEFAULT 0,`lease_until` bigint,`next_run_at` bigint,`attempts` bigint,`mode` varchar(24) NOT NULL,`result` text,`created_at` bigint,`updated_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_run_case_id` (`case_id`),INDEX `idx_ops_run_state` (`state`),CONSTRAINT `uni_ops_run_active_case_id` UNIQUE (`active_case_id`));
CREATE TABLE IF NOT EXISTS `ops_policy` (`id` bigint AUTO_INCREMENT,`group_id` bigint NOT NULL,`enabled` boolean,`service_user_id` bigint,`auto_investigate` boolean,`rule_ids` LONGTEXT,`revision` bigint NOT NULL DEFAULT 1,`scan_at` bigint,`scan_id` bigint,`reconcile_at` bigint,`health` varchar(255),`gap_since` bigint,PRIMARY KEY (`id`),CONSTRAINT `uni_ops_policy_group_id` UNIQUE (`group_id`));
CREATE TABLE IF NOT EXISTS `ops_plan` (`id` bigint AUTO_INCREMENT,`case_id` bigint NOT NULL,`sequence` bigint NOT NULL,`title` varchar(255) NOT NULL,`scope` text,`rationale` text,`payload` LONGTEXT,`evidence_ids` LONGTEXT,`sha256` varchar(64) NOT NULL,`generation` bigint,`evidence_anchor` bigint,`confirmed_generation` bigint,`state` varchar(24) NOT NULL,`created_by` bigint,`created_at` bigint,`confirmed_by` bigint,`confirmed_at` bigint,`decision_note` text,PRIMARY KEY (`id`),UNIQUE INDEX `idx_ops_plan_case_sequence` (`case_id`,`sequence`));
CREATE TABLE IF NOT EXISTS `ops_knowledge` (`id` bigint AUTO_INCREMENT,`group_id` bigint NOT NULL,`title` varchar(255) NOT NULL,`draft` LONGTEXT,`revision` bigint NOT NULL DEFAULT 1,`current_version_id` bigint NOT NULL DEFAULT 0,`created_by` bigint,`updated_by` bigint,`updated_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_knowledge_group_id` (`group_id`));
CREATE TABLE IF NOT EXISTS `ops_knowledge_version` (`id` bigint AUTO_INCREMENT,`item_id` bigint NOT NULL,`group_id` bigint NOT NULL,`sequence` bigint NOT NULL,`title` varchar(255) NOT NULL,`payload` LONGTEXT,`sha256` varchar(64) NOT NULL,`published_by` bigint,`published_at` bigint,`withdrawn_at` bigint,`withdraw_reason` text,PRIMARY KEY (`id`),UNIQUE INDEX `idx_ops_knowledge_sequence` (`item_id`,`sequence`),INDEX `idx_ops_knowledge_version_group_id` (`group_id`));
CREATE TABLE IF NOT EXISTS `ops_knowledge_source` (`id` bigint AUTO_INCREMENT,`group_id` bigint NOT NULL,`name` varchar(255) NOT NULL,`media_type` varchar(120) NOT NULL,`storage_key` varchar(64) NOT NULL,`sha256` varchar(64) NOT NULL,`size` bigint,`description` text,`created_by` bigint,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_ops_knowledge_source_group_id` (`group_id`),CONSTRAINT `uni_ops_knowledge_source_storage_key` UNIQUE (`storage_key`));

-- Archive knowledge automatic ingestion
-- Archive knowledge schema. Generated by go run ./cmd/knowledge-schema.

-- Environment context schema. Generated by go run ./cmd/environment-schema.
CREATE TABLE IF NOT EXISTS `environment_object` (`id` bigint AUTO_INCREMENT,`group_id` bigint,`name` varchar(160),`kind` varchar(32),`description` text,`revision` bigint,`deleted` boolean,`updated_at` bigint,PRIMARY KEY (`id`),INDEX `idx_environment_object_group_id` (`group_id`),INDEX `idx_environment_object_deleted` (`deleted`));
CREATE TABLE IF NOT EXISTS `environment_relation` (`id` bigint AUTO_INCREMENT,`identity` varchar(64),`from_ref` varchar(100),`to_ref` varchar(100),`kind` varchar(32),`status` varchar(24),`from_version` varchar(64),`to_version` varchar(64),`source` varchar(32),`note` text,`valid_until` bigint,`created_by` bigint,`updated_by` bigint,`updated_at` bigint,`revision` bigint,PRIMARY KEY (`id`),INDEX `idx_environment_relation_to_ref` (`to_ref`),INDEX `idx_environment_relation_status` (`status`),INDEX `idx_environment_relation_from_ref` (`from_ref`),CONSTRAINT `uni_environment_relation_identity` UNIQUE (`identity`));
CREATE TABLE IF NOT EXISTS `environment_change` (`id` bigint AUTO_INCREMENT,`relation_id` bigint,`object_ref` varchar(100),`actor_id` bigint,`action` varchar(32),`detail` text,`created_at` bigint,PRIMARY KEY (`id`),INDEX `idx_environment_change_relation_id` (`relation_id`),INDEX `idx_environment_change_object_ref` (`object_ref`),INDEX `idx_environment_change_created_at` (`created_at`));
CREATE TABLE IF NOT EXISTS `environment_discovery` (`version_id` bigint,`actor_id` bigint,`state` varchar(24),`note` text,`next_run` bigint,`lease_until` bigint,`updated_at` bigint,PRIMARY KEY (`version_id`),INDEX `idx_environment_discovery_next_run` (`next_run`));

-- Structured Excel knowledge, immutable source versions.

-- Archive knowledge indexing and section organization.
CREATE TABLE IF NOT EXISTS `knowledge_document_version` (`id` bigint AUTO_INCREMENT,`source_version_id` bigint NOT NULL,`document_id` bigint NOT NULL,`archive_id` bigint NOT NULL,`title` varchar(255),`sequence` bigint,`state` varchar(32),`markdown` LONGTEXT,`summary` LONGTEXT,`summary_state` varchar(32),`digest` varchar(64),`error` varchar(500),`attempts` bigint,`lease` varchar(64),`lease_until` bigint,`next_run` bigint,`updated_at` bigint,`summary_model` varchar(255) DEFAULT '',`summary_recipe` varchar(64) DEFAULT '',`parser_revision` varchar(32) DEFAULT '',`index_revision` varchar(32) DEFAULT '',PRIMARY KEY (`id`),INDEX `idx_knowledge_document_version_document_id` (`document_id`),INDEX `idx_knowledge_document_version_archive_id` (`archive_id`),INDEX `idx_knowledge_document_version_state` (`state`),CONSTRAINT `uni_knowledge_document_version_source_version_id` UNIQUE (`source_version_id`));
CREATE TABLE IF NOT EXISTS `knowledge_document_section` (`id` bigint AUTO_INCREMENT,`version_id` bigint NOT NULL,`position` bigint,`heading` varchar(255),`body` LONGTEXT,PRIMARY KEY (`id`),INDEX `idx_knowledge_document_section_version_id` (`version_id`));
CREATE TABLE IF NOT EXISTS `knowledge_document_workbook` (`version_id` bigint,`data` LONGTEXT,PRIMARY KEY (`version_id`));
CREATE TABLE IF NOT EXISTS `knowledge_document_term` (`term` varchar(64),`section_id` bigint,`version_id` bigint NOT NULL,`weight` bigint NOT NULL,PRIMARY KEY (`term`,`section_id`),INDEX `idx_knowledge_document_term_version_id` (`version_id`));
CREATE TABLE IF NOT EXISTS `knowledge_document_derivation` (`section_id` bigint,`version_id` bigint NOT NULL,`source_digest` varchar(64),`recipe` varchar(64),`model` varchar(255),`state` varchar(32),`content` LONGTEXT,`attempts` bigint,`next_run` bigint,`error` varchar(500),PRIMARY KEY (`section_id`),INDEX `idx_knowledge_document_derivation_version_id` (`version_id`));
-- Encrypted SSH operations credentials and device bindings. No key material.

CREATE TABLE IF NOT EXISTS ops_credential (
  id varchar(36) PRIMARY KEY,
  name varchar(128) NOT NULL,
  group_id bigint NOT NULL,
  disabled boolean NOT NULL DEFAULT false,
  device_only BOOLEAN NOT NULL DEFAULT FALSE,
  ciphertext text NOT NULL,
  key_id varchar(64) NOT NULL,
  record_version bigint NOT NULL,
  updated_by bigint,
  updated_at bigint,
  INDEX idx_ops_credential_group_id (group_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS ops_ssh_connection (
  target_ident varchar(191) PRIMARY KEY,
  target_id bigint NOT NULL,
  group_id bigint NOT NULL,
  enabled boolean NOT NULL,
  protocol VARCHAR(8) NOT NULL DEFAULT 'ssh',
  host varchar(64) NOT NULL,
  port bigint NOT NULL,
  fingerprint varchar(128) NOT NULL,
  credential_id varchar(36) NOT NULL,
  jump_host varchar(64),
  jump_port bigint,
  jump_fingerprint varchar(128),
  jump_credential_id varchar(36),
  log_paths_json text,
  record_version bigint NOT NULL,
  updated_by bigint,
  updated_at bigint,
  INDEX idx_ops_ssh_connection_group_id (group_id),
  INDEX idx_ops_ssh_connection_credential_id (credential_id),
  INDEX idx_ops_ssh_connection_jump_credential_id (jump_credential_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS ops_access_audit (
  id varchar(36) PRIMARY KEY,
  actor_id bigint,
  group_id bigint,
  object_id varchar(191),
  action varchar(48),
  created_at bigint,
  INDEX idx_ops_access_audit_group_id (group_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- Private topology diagrams and immutable file versions.
CREATE TABLE IF NOT EXISTS topology_diagram (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  title VARCHAR(255) NOT NULL,
  site VARCHAR(100) NOT NULL,
  category VARCHAR(32) NOT NULL,
  description TEXT NOT NULL,
  revision BIGINT NOT NULL,
  latest_sequence BIGINT NOT NULL,
  latest_version_id BIGINT NOT NULL,
  current_sequence BIGINT NOT NULL,
  current_version_id BIGINT NOT NULL,
  updated_at BIGINT NOT NULL,
  updated_by VARCHAR(255) NOT NULL,
  deleted BOOLEAN NOT NULL,
  KEY idx_topology_diagram_listing (deleted, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

CREATE TABLE IF NOT EXISTS topology_version (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  diagram_id BIGINT NOT NULL,
  sequence BIGINT NOT NULL,
  source_key VARCHAR(36) NOT NULL,
  source_name VARCHAR(255) NOT NULL,
  source_mime VARCHAR(80) NOT NULL,
  source_size BIGINT NOT NULL,
  source_sha256 VARCHAR(64) NOT NULL,
  preview_key VARCHAR(36) NOT NULL,
  preview_name VARCHAR(255) NOT NULL,
  preview_mime VARCHAR(80) NOT NULL,
  preview_size BIGINT NOT NULL,
  preview_sha256 VARCHAR(64) NOT NULL,
  status VARCHAR(24) NOT NULL,
  claim_token VARCHAR(36) NOT NULL,
  claim_until BIGINT NOT NULL,
  created_at BIGINT NOT NULL,
  created_by VARCHAR(255) NOT NULL,
  preview_by VARCHAR(255) NOT NULL,
  UNIQUE KEY idx_topology_diagram_sequence (diagram_id, sequence),
  KEY idx_topology_conversion (status, claim_until)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;


-- V1.7 managed site access.
CREATE TABLE IF NOT EXISTS `site_access_projection` (
  `site_id` VARCHAR(64) NOT NULL, `version` BIGINT UNSIGNED NOT NULL, `payload` LONGTEXT NOT NULL,
  `confirmed_at` BIGINT NOT NULL, PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS `site_access_user` (
  `person_id` VARCHAR(64) NOT NULL, `issuer` VARCHAR(255) NOT NULL, `subject` VARCHAR(191) NOT NULL,
  `local_id` BIGINT NOT NULL, `group_id` BIGINT NOT NULL DEFAULT 0, `generated` BOOLEAN NOT NULL DEFAULT false,
  PRIMARY KEY (`person_id`), UNIQUE INDEX `idx_site_access_user_local` (`local_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS `site_access_audit` (
  `id` BIGINT NOT NULL AUTO_INCREMENT, `person_id` VARCHAR(64) NOT NULL, `site_id` VARCHAR(64) NOT NULL,
  `target_id` BIGINT NOT NULL, `request_id` VARCHAR(96) NOT NULL, `before` VARCHAR(64) NOT NULL,
  `after` VARCHAR(64) NOT NULL, `created_at` BIGINT NOT NULL, PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS `site_access_event` (
  `key` VARCHAR(64) NOT NULL, `alert_id` BIGINT NOT NULL, `rule_id` BIGINT NOT NULL,
  `people` LONGTEXT NOT NULL, `expires_at` BIGINT NOT NULL, `next_at` BIGINT NOT NULL,
  `attempts` BIGINT NOT NULL DEFAULT 0, PRIMARY KEY (`key`),
  INDEX `idx_site_access_event_expiry` (`expires_at`), INDEX `idx_site_access_event_next` (`next_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
