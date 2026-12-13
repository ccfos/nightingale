CREATE TABLE `users` (
    `id` integer primary key autoincrement,
    `username` varchar(64) not null unique,
    `nickname` varchar(64) not null,
    `password` varchar(128) not null default '',
    `phone` varchar(16) not null default '',
    `email` varchar(64) not null default '',
    `portrait` varchar(255) not null default '',
    `roles` varchar(255) not null,
    `contacts` varchar(1024),
    `maintainer` tinyint(1) not null default 0,
    `disabled` int not null default 0,
    `belong` varchar(16) not null default '',
    `last_active_time` bigint not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);

CREATE UNIQUE INDEX idx_users_username ON `users` (username);

insert into `users`(id, username, nickname, password, roles, create_at, create_by, update_at, update_by) values(1, 'root', 'Admin', 'root.2020', 'Admin', strftime('%s', 'now'), 'system', strftime('%s', 'now'), 'system');

CREATE TABLE `user_group` (
    `id` integer primary key autoincrement,
    `name` varchar(128) not null default '',
    `note` varchar(255) not null default '',
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);
CREATE INDEX `idx_user_group_create_by` ON `user_group` (`create_by` asc);
CREATE INDEX `idx_user_group_update_at` ON `user_group` (`update_at` asc);

insert into user_group(id, name, create_at, create_by, update_at, update_by) values(1, 'demo-root-group', strftime('%s', 'now'), 'root', strftime('%s', 'now'), 'root');

CREATE TABLE `user_group_member` (
    `id` integer primary key autoincrement,
    `group_id` bigint unsigned not null,
    `user_id` bigint unsigned not null
);
CREATE INDEX `idx_user_group_member_group_id` ON `user_group_member` (`group_id` asc);
CREATE INDEX `idx_user_group_member_user_id` ON `user_group_member` (`user_id` asc);

insert into user_group_member(group_id, user_id) values(1, 1);

CREATE TABLE `configs` (
    `id` integer primary key autoincrement,
    `ckey` varchar(191) not null,
    `cval` text not null,
    `note` varchar(1024) not null default '',
    `external` tinyint(1) not null default 0,
    `encrypted` tinyint(1) not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);

CREATE TABLE `role` (
    `id` integer primary key autoincrement,
    `name` varchar(191) not null unique default '',
    `note` varchar(255) not null default ''
);

insert into `role`(name, note) values('Admin', 'Administrator role');
insert into `role`(name, note) values('Standard', 'Ordinary user role');
insert into `role`(name, note) values('Guest', 'Readonly user role');


CREATE TABLE `role_operation`(
    `id` integer primary key autoincrement,
    `role_name` varchar(128) not null,
    `operation` varchar(191) not null
);
CREATE INDEX `idx_role_operation_role_name` ON `role_operation` (`role_name` asc);
CREATE INDEX `idx_role_operation_operation` ON `role_operation` (`operation` asc);

-- Admin is special, who has no concrete operation but can do anything.
insert into `role_operation`(role_name, operation) values('Guest', '/metric/explorer');
insert into `role_operation`(role_name, operation) values('Guest', '/object/explorer');
insert into `role_operation`(role_name, operation) values('Guest', '/log/explorer');
insert into `role_operation`(role_name, operation) values('Guest', '/trace/explorer');
insert into `role_operation`(role_name, operation) values('Guest', '/help/version');
insert into `role_operation`(role_name, operation) values('Guest', '/help/contact');

insert into `role_operation`(role_name, operation) values('Standard', '/metric/explorer');
insert into `role_operation`(role_name, operation) values('Standard', '/object/explorer');
insert into `role_operation`(role_name, operation) values('Standard', '/log/explorer');
insert into `role_operation`(role_name, operation) values('Standard', '/trace/explorer');
insert into `role_operation`(role_name, operation) values('Standard', '/help/version');
insert into `role_operation`(role_name, operation) values('Standard', '/help/contact');
insert into `role_operation`(role_name, operation) values('Standard', '/help/servers');
insert into `role_operation`(role_name, operation) values('Standard', '/help/migrate');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-rules-built-in');
insert into `role_operation`(role_name, operation) values('Standard', '/dashboards-built-in');
insert into `role_operation`(role_name, operation) values('Standard', '/trace/dependencies');

insert into `role_operation`(role_name, operation) values('Admin', '/help/source');
insert into `role_operation`(role_name, operation) values('Admin', '/help/sso');
insert into `role_operation`(role_name, operation) values('Admin', '/help/notification-tpls');
insert into `role_operation`(role_name, operation) values('Admin', '/help/notification-settings');

insert into `role_operation`(role_name, operation) values('Standard', '/users');
insert into `role_operation`(role_name, operation) values('Standard', '/user-groups');
insert into `role_operation`(role_name, operation) values('Standard', '/user-groups/add');
insert into `role_operation`(role_name, operation) values('Standard', '/user-groups/put');
insert into `role_operation`(role_name, operation) values('Standard', '/user-groups/del');
insert into `role_operation`(role_name, operation) values('Standard', '/busi-groups');
insert into `role_operation`(role_name, operation) values('Standard', '/busi-groups/add');
insert into `role_operation`(role_name, operation) values('Standard', '/busi-groups/put');
insert into `role_operation`(role_name, operation) values('Standard', '/busi-groups/del');
insert into `role_operation`(role_name, operation) values('Standard', '/targets');
insert into `role_operation`(role_name, operation) values('Standard', '/targets/add');
insert into `role_operation`(role_name, operation) values('Standard', '/targets/put');
insert into `role_operation`(role_name, operation) values('Standard', '/targets/del');
insert into `role_operation`(role_name, operation) values('Standard', '/dashboards');
insert into `role_operation`(role_name, operation) values('Standard', '/dashboards/add');
insert into `role_operation`(role_name, operation) values('Standard', '/dashboards/put');
insert into `role_operation`(role_name, operation) values('Standard', '/dashboards/del');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-rules');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-rules/add');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-rules/put');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-rules/del');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-mutes');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-mutes/add');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-mutes/del');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-subscribes');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-subscribes/add');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-subscribes/put');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-subscribes/del');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-cur-events');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-cur-events/del');
insert into `role_operation`(role_name, operation) values('Standard', '/alert-his-events');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tpls');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tpls/add');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tpls/put');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tpls/del');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tasks');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tasks/add');
insert into `role_operation`(role_name, operation) values('Standard', '/job-tasks/put');
insert into `role_operation`(role_name, operation) values('Standard', '/recording-rules');
insert into `role_operation`(role_name, operation) values('Standard', '/recording-rules/add');
insert into `role_operation`(role_name, operation) values('Standard', '/recording-rules/put');
insert into `role_operation`(role_name, operation) values('Standard', '/recording-rules/del');

-- for alert_rule | collect_rule | mute | dashboard grouping
CREATE TABLE `busi_group` (
    `id` integer primary key autoincrement,
    `name` varchar(191) not null unique,
    `label_enable` tinyint(1) not null default 0,
    `label_value` varchar(191) not null default '',
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);

insert into busi_group(id, name, create_at, create_by, update_at, update_by) values(1, 'Default Busi Group', strftime('%s', 'now'), 'root', strftime('%s', 'now'), 'root');

CREATE TABLE `busi_group_member` (
    `id` integer primary key autoincrement,
    `busi_group_id` bigint not null,
    `user_group_id` bigint not null,
    `perm_flag` char(2) not null
);
CREATE INDEX `idx_busi_group_member_busi_group_id` ON `busi_group_member` (`busi_group_id` asc);
CREATE INDEX `idx_busi_group_member_user_group_id` ON `busi_group_member` (`user_group_id` asc);

insert into busi_group_member(busi_group_id, user_group_id, perm_flag) values(1, 1, 'rw');

-- for dashboard new version
CREATE TABLE `board` (
    `id` integer primary key autoincrement,
    `group_id` bigint not null default 0,
    `name` varchar(191) not null,
    `ident` varchar(200) not null default '',
    `tags` varchar(255) not null,
    `public` tinyint(1) not null default 0,
    `built_in` tinyint(1) not null default 0,
    `hide` tinyint(1) not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    `note` varchar(1024) not null default '',
    `public_cate` bigint not null default 0
);
CREATE UNIQUE INDEX idx_board_group_id_name ON `board` (group_id, name);
CREATE INDEX `idx_board_ident` ON `board` (`ident` asc);

-- for dashboard new version
CREATE TABLE `board_payload` (
    `id` bigint unsigned not null unique,
    `payload` mediumtext not null
);

CREATE TABLE `chart` (
    `id` integer primary key autoincrement,
    `group_id` integer not null,
    `configs` text,
    `weight` integer not null default 0
);

CREATE INDEX idx_chart_group_id ON `chart` (group_id);

CREATE TABLE `chart_share` (
    `id` integer primary key autoincrement,
    `cluster` varchar(128) not null,
    `datasource_id` bigint unsigned not null default 0,
    `configs` text,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default ''
);
CREATE INDEX `idx_chart_share_create_at` ON `chart_share` (`create_at` asc);

CREATE TABLE `alert_rule` (
    `id` integer primary key autoincrement,
    `group_id` bigint not null default 0,
    `cate` varchar(128) not null,
    `datasource_ids` varchar(255) not null default '',
    `cluster` varchar(128) not null,
    `name` varchar(255) not null,
    `note` varchar(1024) not null default '',
    `prod` varchar(255) not null default '',
    `algorithm` varchar(255) not null default '',
    `algo_params` varchar(255),
    `delay` int not null default 0,
    `severity` tinyint(1) not null,
    `disabled` tinyint(1) not null,
    `prom_for_duration` int not null,
    `rule_config` text not null,
    `prom_ql` text not null,
    `prom_eval_interval` int not null,
    `enable_stime` varchar(255) not null default '00:00',
    `enable_etime` varchar(255) not null default '23:59',
    `enable_days_of_week` varchar(255) not null default '',
    `enable_in_bg` tinyint(1) not null default 0,
    `notify_recovered` tinyint(1) not null,
    `notify_channels` varchar(255) not null default '',
    `notify_groups` varchar(255) not null default '',
    `notify_repeat_step` int not null default 0,
    `notify_max_number` int not null default 0,
    `recover_duration` int not null default 0 ,
    `callbacks` varchar(4096) not null default '',
    `runbook_url` varchar(4096),
    `append_tags` varchar(255) not null default '',
    `annotations` text not null,
    `extra_config` text not null,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default '',
    `cron_pattern` varchar(64),
    `time_zone` varchar(64) not null default '',
    `datasource_queries` text
);
CREATE INDEX `idx_alert_rule_group_id` ON `alert_rule` (`group_id` asc);
CREATE INDEX `idx_alert_rule_update_at` ON `alert_rule` (`update_at` asc);

CREATE TABLE `alert_mute` (
    `id` integer primary key autoincrement,
    `group_id` bigint not null default 0,
    `prod` varchar(255) not null default '',
    `note` varchar(1024) not null default '',
    `cate` varchar(128) not null,
    `cluster` varchar(128) not null,
    `datasource_ids` varchar(255) not null default '',
    `tags` varchar(4096) default '[]',
    `cause` varchar(255) not null default '',
    `btime` bigint not null default 0,
    `etime` bigint not null default 0,
    `disabled` tinyint(1) not null default 0,
    `mute_time_type` tinyint(1) not null default 0,
    `periodic_mutes` varchar(4096) not null default '',
    `severities` varchar(32) not null default '',
    `mute_type` int not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);
CREATE INDEX `idx_alert_mute_create_at` ON `alert_mute` (`create_at` asc);
CREATE INDEX `idx_alert_mute_group_id` ON `alert_mute` (`group_id` asc);

CREATE TABLE `alert_subscribe` (
    `id` integer primary key autoincrement,
    `name` varchar(255) not null default '',
    `disabled` tinyint(1) not null default 0,
    `group_id` bigint not null default 0,
    `prod` varchar(255) not null default '',
    `cate` varchar(128) not null,
    `datasource_ids` varchar(255) not null default '',
    `cluster` varchar(128) not null,
    `rule_id` bigint not null default 0,
    `severities` varchar(32) not null default '',
    `tags` varchar(4096) not null default '',
    `redefine_severity` tinyint(1) default 0,
    `new_severity` tinyint(1) not null,
    `redefine_channels` tinyint(1) default 0,
    `new_channels` varchar(255) not null default '',
    `user_group_ids` varchar(250) not null,
    `busi_groups` VARCHAR(4096) NOT NULL DEFAULT '[]',
    `note` VARCHAR(1024) DEFAULT '',
    `rule_ids` VARCHAR(1024) DEFAULT '',
    `webhooks` text not null,
    `extra_config` text not null,
    `redefine_webhooks` tinyint(1) default 0,
    `for_duration` bigint not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);
CREATE INDEX `idx_alert_subscribe_update_at` ON `alert_subscribe` (`update_at` asc);
CREATE INDEX `idx_alert_subscribe_group_id` ON `alert_subscribe` (`group_id` asc);


CREATE TABLE `target` (
    `id` integer primary key autoincrement,
    `group_id` bigint not null default 0,
    `ident` varchar(191) not null unique,
    `note` varchar(255) not null default '',
    `tags` varchar(512) not null default '',
    `host_ip` varchar(15) default '',
    `agent_version` varchar(255) default '',
    `host_tags` text,
    `engine_name` varchar(255) default '',
    `os` varchar(31) default '',
    `update_at` bigint not null default 0
);

CREATE INDEX `idx_target_group_id` ON `target` (`group_id` asc);
CREATE UNIQUE INDEX idx_target_ident ON `target` (ident);
CREATE INDEX idx_host_ip ON `target` (host_ip);
CREATE INDEX idx_agent_version ON `target` (agent_version);
CREATE INDEX idx_engine_name ON `target` (engine_name);
CREATE INDEX idx_os ON `target` (os);

CREATE TABLE `metric_view` (
    `id` integer primary key autoincrement,
    `name` varchar(191) not null default '',
    `cate` tinyint(1) not null,
    `configs` varchar(8192) not null default '',
    `create_at` bigint not null default 0,
    `create_by` bigint not null default 0,
    `update_at` bigint not null default 0
);
CREATE INDEX `idx_metric_view_create_by` ON `metric_view` (`create_by` asc);

insert into metric_view(name, cate, configs) values('Host View', 0, '{"filters":[{"oper":"=","label":"__name__","value":"cpu_usage_idle"}],"dynamicLabels":[],"dimensionLabels":[{"label":"ident","value":""}]}');

CREATE TABLE `recording_rule` (
    `id` integer primary key autoincrement,
    `group_id` bigint not null default '0',
    `datasource_ids` varchar(255) not null default '',
    `cluster` varchar(128) not null,
    `name` varchar(255) not null,
    `note` varchar(255) not null,
    `disabled` tinyint(1) not null default 0,
    `prom_ql` varchar(8192) not null,
    `prom_eval_interval` int not null,
    `cron_pattern` varchar(255) default '',
    `append_tags` varchar(255) default '',
    `query_configs` text not null,
    `create_at` bigint default '0',
    `create_by` varchar(64) default '',
    `update_at` bigint default '0',
    `update_by` varchar(64) default '',
    `datasource_queries` text
);
CREATE INDEX `idx_recording_rule_group_id` ON `recording_rule` (`group_id` asc);
CREATE INDEX `idx_recording_rule_update_at` ON `recording_rule` (`update_at` asc);

CREATE TABLE `alert_aggr_view` (
    `id` integer primary key autoincrement,
    `name` varchar(191) not null default '',
    `rule` varchar(2048) not null default '',
    `cate` tinyint(1) not null,
    `create_at` bigint not null default 0,
    `create_by` bigint not null default 0,
    `update_at` bigint not null default 0
);
CREATE INDEX `idx_alert_aggr_view_create_by` ON `alert_aggr_view` (`create_by` asc);

insert into alert_aggr_view(name, rule, cate) values('By BusiGroup, Severity', 'field:group_name::field:severity', 0);
insert into alert_aggr_view(name, rule, cate) values('By RuleName', 'field:rule_name', 0);

CREATE TABLE `alert_cur_event` (
    `id` integer primary key autoincrement,
    `cate` varchar(128) not null,
    `datasource_id` bigint not null default 0,
    `cluster` varchar(128) not null,
    `group_id` bigint unsigned not null,
    `group_name` varchar(255) not null default '',
    `hash` varchar(64) not null,
    `rule_id` bigint unsigned not null,
    `rule_name` varchar(255) not null,
    `rule_note` varchar(2048) not null default 'alert rule note',
    `rule_prod` varchar(255) not null default '',
    `rule_algo` varchar(255) not null default '',
    `severity` tinyint(1) not null,
    `prom_for_duration` int not null,
    `prom_ql` varchar(8192) not null,
    `prom_eval_interval` int not null,
    `callbacks` varchar(255) not null default '',
    `runbook_url` varchar(255),
    `notify_recovered` tinyint(1) not null,
    `notify_channels` varchar(255) not null default '',
    `notify_groups` varchar(255) not null default '',
    `notify_repeat_next` bigint not null default 0,
    `notify_cur_number` int not null default 0,
    `target_ident` varchar(191) not null default '',
    `target_note` varchar(191) not null default '',
    `dispatch_id` varchar(36) NOT NULL DEFAULT '',
    `incident_id` varchar(36) NOT NULL DEFAULT '',
    `incident_sequence` bigint NOT NULL DEFAULT 0,
    `first_trigger_time` bigint,
    `trigger_time` bigint not null,
    `trigger_value` varchar(2048) not null,
    `annotations` text not null,
    `rule_config` text not null,
    `tags` varchar(1024) not null default ''
);
CREATE INDEX `idx_alert_cur_event_hash` ON `alert_cur_event` (`hash` asc);
CREATE INDEX `idx_alert_cur_event_rule_id` ON `alert_cur_event` (`rule_id` asc);
CREATE INDEX `idx_alert_cur_event_trigger_time_group_id` ON `alert_cur_event` (`trigger_time`, `group_id` asc);
CREATE INDEX `idx_alert_cur_event_notify_repeat_next` ON `alert_cur_event` (`notify_repeat_next` asc);

CREATE TABLE `alert_his_event` (
    `id` integer primary key autoincrement,
    `is_recovered` tinyint(1) not null,
    `cate` varchar(128) not null,
    `datasource_id` bigint not null default 0,
    `cluster` varchar(128) not null,
    `group_id` bigint unsigned not null,
    `group_name` varchar(255) not null default '',
    `hash` varchar(64) not null,
    `rule_id` bigint unsigned not null,
    `rule_name` varchar(255) not null,
    `rule_note` varchar(2048) not null default 'alert rule note',
    `rule_prod` varchar(255) not null default '',
    `rule_algo` varchar(255) not null default '',
    `severity` tinyint(1) not null,
    `prom_for_duration` int not null,
    `prom_ql` varchar(8192) not null,
    `prom_eval_interval` int not null,
    `callbacks` varchar(255) not null default '',
    `runbook_url` varchar(255),
    `notify_recovered` tinyint(1) not null,
    `notify_channels` varchar(255) not null default '',
    `notify_groups` varchar(255) not null default '',
    `notify_cur_number` int not null default 0,
    `target_ident` varchar(191) not null default '',
    `target_note` varchar(191) not null default '',
    `dispatch_id` varchar(36) NOT NULL DEFAULT '',
    `incident_id` varchar(36) NOT NULL DEFAULT '',
    `incident_sequence` bigint NOT NULL DEFAULT 0,
    `first_trigger_time` bigint,
    `trigger_time` bigint not null,
    `trigger_value` varchar(2048) not null,
    `recover_time` bigint not null default 0,
    `last_eval_time` bigint not null default 0,
    `original_tags` varchar(8192),
    `tags` varchar(1024) not null default '',
    `annotations` text not null,
    `rule_config` text not null
);
CREATE INDEX `idx_alert_his_event_last_eval_time` ON `alert_his_event` (`last_eval_time` asc);
CREATE INDEX `idx_alert_his_event_hash` ON `alert_his_event` (`hash` asc);
CREATE INDEX `idx_alert_his_event_rule_id` ON `alert_his_event` (`rule_id` asc);
CREATE INDEX `idx_alert_his_event_trigger_time_group_id` ON `alert_his_event` (`trigger_time`, `group_id` asc);
CREATE INDEX `idx_group_last_eval_time` ON `alert_his_event` (`group_id`, `last_eval_time` asc);

CREATE TABLE `board_busigroup` (
  `busi_group_id` bigint(20) NOT NULL DEFAULT '0',
  `board_id` bigint(20) NOT NULL DEFAULT '0',
  primary key (`busi_group_id`, `board_id`)
);

CREATE TABLE `builtin_components` (
  `id` integer primary key autoincrement,
  `ident` varchar(191) not null,
  `logo` varchar(191) not null,
  `readme` text not null,
  `created_at` bigint(20) not null default 0,
  `created_by` varchar(191) not null default '',
  `updated_at` bigint(20) not null default 0,
  `updated_by` varchar(191) not null default ''
);
CREATE INDEX `idx_builtin_components_ident` ON `builtin_components` (`ident` asc);

CREATE TABLE `builtin_payloads` (
  `id` integer primary key autoincrement,
  `component_id` integer not null default 0,
  `uuid` integer not null,
  `type` varchar(191) not null,
  `component` varchar(191) not null,
  `cate` varchar(191) not null,
  `name` varchar(191) not null,
  `tags` varchar(191) not null default '',
  `content` longtext not null,
  `note` varchar(1024) not null default '',
  `created_at` bigint(20) not null default 0,
  `created_by` varchar(191) not null default '',
  `updated_at` bigint(20) not null default 0,
  `updated_by` varchar(191) not null default ''
);
CREATE INDEX `idx_builtin_payloads_component` ON `builtin_payloads` (`component` asc);
CREATE INDEX `idx_builtin_payloads_name` ON `builtin_payloads` (`name` asc);
CREATE INDEX `idx_builtin_payloads_cate` ON `builtin_payloads` (`cate` asc);
CREATE INDEX `idx_builtin_payloads_type` ON `builtin_payloads` (`type` asc);
CREATE INDEX idx_uuid ON `builtin_payloads` (uuid);


CREATE TABLE `notification_record` (
    `id` integer primary key autoincrement,
    `notify_rule_id` integer not null default 0,
    `event_id` integer not null,
    `sub_id` integer,
    `channel` varchar(255) not null,
    `status` integer,
    `target` varchar(1024) not null,
    `details` varchar(2048) default '',
    `created_at` integer not null
);
CREATE INDEX idx_evt ON notification_record (event_id);
CREATE INDEX idx_nr_rule_created_evt ON notification_record (notify_rule_id, created_at, event_id);
CREATE INDEX idx_nr_created_at ON notification_record (created_at);

CREATE TABLE `task_tpl` (
    `id`        integer primary key autoincrement,
    `group_id`  int unsigned not null,
    `title`     varchar(255) not null default '',
    `account`   varchar(64)  not null,
    `batch`     int unsigned not null default 0,
    `tolerance` int unsigned not null default 0,
    `timeout`   int unsigned not null default 0,
    `pause`     varchar(255) not null default '',
    `script`    text         not null,
    `args`      varchar(512) not null default '',
    `tags`      varchar(255) not null default '',
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);
CREATE INDEX `idx_task_tpl_group_id` ON `task_tpl` (`group_id` asc);

CREATE TABLE `task_tpl_host` (
    `ii`   integer primary key autoincrement,
    `id`   int unsigned not null,
    `host` varchar(128)  not null
);
CREATE INDEX `idx_task_tpl_host_id_host` ON `task_tpl_host` (`id`, `host` asc);

CREATE TABLE `task_record` (
    `id` integer primary key autoincrement,
    `event_id` bigint not null default 0,
    `group_id` bigint not null,
    `ibex_address`   varchar(128) not null,
    `ibex_auth_user` varchar(128) not null default '',
    `ibex_auth_pass` varchar(128) not null default '',
    `title`     varchar(255)    not null default '',
    `account`   varchar(64)     not null,
    `batch`     int unsigned    not null default 0,
    `tolerance` int unsigned    not null default 0,
    `timeout`   int unsigned    not null default 0,
    `pause`     varchar(255)    not null default '',
    `script`    text            not null,
    `args`      varchar(512)    not null default '',
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default ''
);
CREATE INDEX `idx_task_record_create_at_group_id` ON `task_record` (`create_at`, `group_id` asc);
CREATE INDEX `idx_task_record_create_by` ON `task_record` (`create_by` asc);
CREATE INDEX `idx_task_record_event_id` ON `task_record` (`event_id` asc);


CREATE TABLE `alerting_engines` (
    `id` integer primary key autoincrement,
    `instance` varchar(128) not null default '',
    `datasource_id` bigint not null default 0,
    `engine_cluster` varchar(128) not null default '',
    `clock` bigint not null
);

CREATE TABLE `datasource`
(
    `id` integer primary key autoincrement,
    `name` varchar(191) not null default '' unique,
    `description` varchar(255) not null default '',
    `category` varchar(255) not null default '',
    `plugin_id` int unsigned not null default 0,
    `plugin_type` varchar(255) not null default '',
    `plugin_type_name` varchar(255) not null default '',
    `cluster_name` varchar(255) not null default '',
    `settings` text not null,
    `status` varchar(255) not null default '',
    `http` varchar(4096) not null default '',
    `auth` varchar(8192) not null default '',
    `is_default` tinyint not null default 0,
    `weight` int not null default 0,
    `created_at` bigint not null default 0,
    `created_by` varchar(64) not null default '',
    `updated_at` bigint not null default 0,
    `updated_by` varchar(64) not null default ''
);

CREATE UNIQUE INDEX idx_datasource_name ON datasource (name);

CREATE TABLE `builtin_cate` (
    `id` integer primary key autoincrement,
    `name` varchar(191) not null,
    `user_id` bigint not null default 0
);

CREATE TABLE `notify_tpl` (
    `id` integer primary key autoincrement,
    `channel` varchar(32) not null unique,
    `name` varchar(255) not null,
    `content` text not null,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);

CREATE UNIQUE INDEX idx_notify_tpl_channel ON notify_tpl (channel);

CREATE TABLE `sso_config` (
    `id` integer primary key autoincrement,
    `name` varchar(191) not null unique,
    `content` text not null,
    `update_at` bigint not null default 0
);

CREATE UNIQUE INDEX idx_sso_config_name ON sso_config (name);

CREATE TABLE `es_index_pattern` (
    `id` integer primary key autoincrement,
    `datasource_id` bigint not null default 0,
    `name` varchar(191) not null,
    `time_field` varchar(128) not null default '@timestamp',
    `allow_hide_system_indices` tinyint(1) not null default 0,
    `fields_format` varchar(4096) not null default '',
    `cross_cluster_enabled` int not null default 0,
    `weight` int not null default 0,
    `create_at` bigint default '0',
    `create_by` varchar(64) default '',
    `update_at` bigint default '0',
    `update_by` varchar(64) default '',
    unique (`datasource_id`, `name`)
);

CREATE UNIQUE INDEX idx_es_index_pattern_datasource_id_name ON es_index_pattern (datasource_id, name);

CREATE TABLE `builtin_metrics` (
    `id` integer primary key autoincrement,
    `collector` varchar(191) NOT NULL,
    `typ` varchar(191) NOT NULL,
    `name` varchar(191) NOT NULL,
    `unit` varchar(191) NOT NULL,
    `lang` varchar(191) NOT NULL DEFAULT '',
    `note` varchar(4096) NOT NULL,
    `expression` varchar(4096) NOT NULL,
    `expression_type` varchar(32) NOT NULL DEFAULT 'promql',
    `metric_type` varchar(191) NOT NULL DEFAULT '',
    `extra_fields` text,
    `created_at` bigint NOT NULL DEFAULT 0,
    `created_by` varchar(191) NOT NULL DEFAULT '',
    `updated_at` bigint NOT NULL DEFAULT 0,
    `updated_by` varchar(191) NOT NULL DEFAULT '',
    `uuid integer` not null default 0
);

CREATE INDEX idx_collector ON builtin_metrics (collector);
CREATE INDEX idx_typ ON builtin_metrics (typ);
CREATE INDEX idx_builtinmetric_name ON builtin_metrics (name);
CREATE INDEX idx_lang ON builtin_metrics (lang);


CREATE TABLE `metric_filter` (
  `id` integer primary key autoincrement,
  `name` varchar(191) NOT NULL,
  `configs` varchar(4096) NOT NULL,
  `groups_perm` text,
  `create_at` bigint NOT NULL DEFAULT '0',
  `create_by` varchar(191) NOT NULL DEFAULT '',
  `update_at` bigint NOT NULL DEFAULT '0',
  `update_by` varchar(191) NOT NULL DEFAULT ''
);
CREATE INDEX `idx_metric_filter_name` ON `metric_filter` (`name` asc);

CREATE TABLE `target_busi_group` (
    `id` integer primary key autoincrement,
    `target_ident` varchar(191) not null,
    `group_id` integer not null,
    `update_at` integer not null
);

CREATE UNIQUE INDEX idx_target_busi_group ON target_busi_group (target_ident, group_id);


CREATE TABLE `dash_annotation` (
    `id` integer primary key autoincrement,
    `dashboard_id` bigint not null,
    `panel_id` varchar(191) not null,
    `tags` text,
    `description` text,
    `config` text,
    `time_start` bigint not null default 0,
    `time_end` bigint not null default 0,
    `create_at` bigint not null default 0,
    `create_by` varchar(64) not null default '',
    `update_at` bigint not null default 0,
    `update_by` varchar(64) not null default ''
);

CREATE TABLE `task_meta`
(
    `id`          integer primary key autoincrement,
    `title`       varchar(255)    not null default '',
    `account`     varchar(64)     not null,
    `batch`       int unsigned    not null default 0,
    `tolerance`   int unsigned    not null default 0,
    `timeout`     int unsigned    not null default 0,
    `pause`       varchar(255)    not null default '',
    `script`      text            not null,
    `args`        varchar(512)    not null default '',
    `stdin`       varchar(1024)   not null default '',
    `creator`     varchar(64)     not null default '',
    `created`     timestamp       not null default CURRENT_TIMESTAMP
);
CREATE INDEX `idx_task_meta_creator` ON `task_meta` (`creator` asc);
CREATE INDEX `idx_task_meta_created` ON `task_meta` (`created` asc);


/* start|cancel|kill|pause */
CREATE TABLE `task_action`
(
    `id`     integer primary key autoincrement,
    `action` varchar(32)     not null,
    `clock`  bigint          not null default 0
);

CREATE TABLE `task_scheduler`
(
    `id`        bigint unsigned not null,
    `scheduler` varchar(128)    not null default ''
);
CREATE INDEX `idx_task_scheduler_id_scheduler` ON `task_scheduler` (`id`, `scheduler` asc);

CREATE TABLE `task_scheduler_health`
(
    `scheduler` varchar(128) not null unique,
    `clock`     bigint       not null
);
CREATE INDEX `idx_task_scheduler_health_clock` ON `task_scheduler_health` (`clock` asc);

CREATE TABLE `task_host_doing`
(
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `clock`  bigint          not null default 0,
    `action` varchar(16)     not null
);
CREATE INDEX `idx_task_host_doing_id` ON `task_host_doing` (`id` asc);
CREATE INDEX `idx_task_host_doing_host` ON `task_host_doing` (`host` asc);

CREATE TABLE task_host_0
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_1
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_2
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_3
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_4
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_5
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_6
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_7
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_8
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_9
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_10
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_11
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_12
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_13
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_14
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_15
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_16
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_17
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_18
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_19
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_20
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_21
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_22
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_23
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_24
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_25
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_26
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_27
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_28
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_29
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_30
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_31
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_32
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_33
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_34
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_35
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_36
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_37
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_38
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_39
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_40
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_41
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_42
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_43
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_44
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_45
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_46
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_47
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_48
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_49
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_50
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_51
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_52
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_53
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_54
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_55
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_56
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_57
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_58
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_59
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_60
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_61
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_62
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_63
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_64
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_65
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_66
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_67
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_68
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_69
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_70
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_71
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_72
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_73
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_74
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_75
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_76
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_77
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_78
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_79
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_80
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_81
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_82
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_83
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_84
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_85
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_86
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_87
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_88
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_89
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_90
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_91
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_92
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_93
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_94
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_95
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_96
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_97
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_98
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

CREATE TABLE task_host_99
(
    `ii`     integer primary key autoincrement,
    `id`     bigint unsigned not null,
    `host`   varchar(128)    not null,
    `status` varchar(32)     not null,
    `stdout` text,
    `stderr` text,
    unique (`id`, `host`)
);

-- Archive management: isolated records, immutable versions, private files and edit leases.

CREATE TABLE IF NOT EXISTS archive_record (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  category varchar(24) NOT NULL,
  title varchar(255) NOT NULL,
  state varchar(16) NOT NULL,
  metadata TEXT,
  department varchar(255),
  location varchar(255),
  person varchar(255),
  result varchar(24),
  level varchar(8),
  start_at varchar(40),
  primary_document_id INTEGER,
  revision INTEGER NOT NULL DEFAULT 1,
  deleted numeric NOT NULL DEFAULT false,
  create_at INTEGER,
  create_by INTEGER,
  create_name varchar(255),
  update_at INTEGER,
  update_by INTEGER,
  update_name varchar(255)
);

CREATE INDEX IF NOT EXISTS idx_archive_record_deleted ON archive_record(deleted);

CREATE INDEX IF NOT EXISTS idx_archive_record_state ON archive_record(state);

CREATE INDEX IF NOT EXISTS idx_archive_category_updated ON archive_record(category,update_at);

CREATE TABLE IF NOT EXISTS archive_document (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  archive_id INTEGER NOT NULL,
  title varchar(255) NOT NULL,
  purpose varchar(24) NOT NULL,
  kind varchar(16) NOT NULL,
  source_document_id INTEGER,
  source_version_id INTEGER,
  current_version_id INTEGER,
  deleted numeric NOT NULL DEFAULT false,
  create_at INTEGER,
  create_by INTEGER,
  update_at INTEGER
);

CREATE INDEX IF NOT EXISTS idx_archive_document_archive_id ON archive_document(archive_id);

CREATE TABLE IF NOT EXISTS archive_document_version (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  document_id INTEGER NOT NULL,
  sequence INTEGER NOT NULL,
  blob_id INTEGER,
  body TEXT,
  asset_ids TEXT,
  has_content numeric NOT NULL DEFAULT false,
  size INTEGER,
  description varchar(1000),
  create_at INTEGER,
  create_by INTEGER,
  create_name varchar(255)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_archive_document_seq ON archive_document_version(document_id,sequence);

CREATE TABLE IF NOT EXISTS archive_version (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  archive_id INTEGER NOT NULL,
  sequence INTEGER NOT NULL,
  snapshot TEXT,
  action varchar(32) NOT NULL,
  create_at INTEGER,
  create_by INTEGER,
  create_name varchar(255)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_archive_version_seq ON archive_version(archive_id,sequence);

CREATE TABLE IF NOT EXISTS archive_blob (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  archive_id INTEGER NOT NULL,
  document_id INTEGER,
  storage_key varchar(64) NOT NULL,
  name varchar(255) NOT NULL,
  content_type varchar(100) NOT NULL,
  kind varchar(16) NOT NULL,
  size INTEGER,
  sha256 varchar(64) NOT NULL,
  create_at INTEGER,
  create_by INTEGER,
  asset numeric NOT NULL DEFAULT false,
  staged numeric NOT NULL DEFAULT false
 ,
  CONSTRAINT uni_archive_blob_storage_key UNIQUE (storage_key)
);

CREATE INDEX IF NOT EXISTS idx_archive_blob_staged ON archive_blob(staged);


CREATE INDEX IF NOT EXISTS idx_archive_blob_document_id ON archive_blob(document_id);

CREATE INDEX IF NOT EXISTS idx_archive_blob_archive_id ON archive_blob(archive_id);

CREATE TABLE IF NOT EXISTS archive_edit_lease (
  document_id INTEGER PRIMARY KEY,
  session_id varchar(64) NOT NULL,
  epoch INTEGER NOT NULL DEFAULT 0,
  owner_id INTEGER,
  owner_name varchar(255),
  expires_at INTEGER,
  base_version_id INTEGER
);

CREATE TABLE IF NOT EXISTS archive_draft (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  document_id INTEGER NOT NULL,
  owner_id INTEGER NOT NULL,
  base_version_id INTEGER,
  body TEXT,
  mode varchar(16),
  markdown TEXT,
  update_at INTEGER
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_archive_draft_owner ON archive_draft(document_id,owner_id);

CREATE TABLE IF NOT EXISTS archive_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  archive_id INTEGER NOT NULL,
  document_id INTEGER,
  action varchar(32) NOT NULL,
  detail TEXT,
  actor_id INTEGER,
  actor_username varchar(64),
  actor_name varchar(255),
  create_at INTEGER
);

CREATE INDEX IF NOT EXISTS idx_archive_log_created ON archive_log(archive_id,create_at);

CREATE TABLE IF NOT EXISTS archive_bookmark (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  document_id INTEGER NOT NULL,
  owner_id INTEGER NOT NULL,
  version_id INTEGER,
  position TEXT,
  update_at INTEGER
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_archive_bookmark_owner ON archive_bookmark(document_id,owner_id);

CREATE TABLE IF NOT EXISTS archive_export (
  id varchar(64) PRIMARY KEY,
  archive_id INTEGER NOT NULL,
  archive_version_id INTEGER,
  document_id INTEGER,
  document_version_id INTEGER,
  format varchar(16),
  state varchar(16) NOT NULL,
  error TEXT,
  storage_key varchar(100),
  file_name varchar(255),
  create_at INTEGER,
  create_by INTEGER,
  update_at INTEGER
);

CREATE INDEX IF NOT EXISTS idx_archive_export_state ON archive_export(state);

CREATE INDEX IF NOT EXISTS idx_archive_export_archive_id ON archive_export(archive_id);
-- CMDB inventory schema. Uses the configured center database; contains no asset data.

CREATE TABLE IF NOT EXISTS "cmdb_room" (
    "id" varchar(36) PRIMARY KEY,
    "name" varchar(160)
);

CREATE UNIQUE INDEX IF NOT EXISTS "idx_cmdb_room_name" ON "cmdb_room" ("name");

CREATE TABLE IF NOT EXISTS "cmdb_rack" (
    "id" varchar(36) PRIMARY KEY,
    "room_id" varchar(36),
    "name" varchar(160),
    "units" bigint,
    "version" bigint
);

CREATE UNIQUE INDEX IF NOT EXISTS "rack_name" ON "cmdb_rack" ("room_id", "name");

CREATE TABLE IF NOT EXISTS "cmdb_device" (
    "id" varchar(36) PRIMARY KEY,
    "serial" varchar(240),
    "rack_id" varchar(36),
    "start" bigint,
    "end" bigint,
    "version" bigint,
    "deleted" boolean,
    "payload" text,
    "updated_at" datetime
);

CREATE UNIQUE INDEX IF NOT EXISTS "idx_cmdb_device_serial" ON "cmdb_device" ("serial");

CREATE INDEX IF NOT EXISTS "idx_cmdb_device_rack_id" ON "cmdb_device" ("rack_id");

CREATE INDEX IF NOT EXISTS "idx_cmdb_device_deleted" ON "cmdb_device" ("deleted");

CREATE TABLE IF NOT EXISTS "cmdb_device_disk" (
    "id" integer PRIMARY KEY AUTOINCREMENT,
    "asset_id" varchar(36),
    "position" bigint,
    "model" varchar(240),
    "description" text,
    "count" bigint
);

CREATE INDEX IF NOT EXISTS "idx_cmdb_device_disk_asset_id" ON "cmdb_device_disk" ("asset_id");

CREATE TABLE IF NOT EXISTS "cmdb_change" (
    "id" integer PRIMARY KEY AUTOINCREMENT,
    "asset_id" varchar(36),
    "user_id" bigint,
    "action" varchar(40),
    "before" text,
    "after" text,
    "created_at" datetime
);

CREATE INDEX IF NOT EXISTS "idx_cmdb_change_asset_id" ON "cmdb_change" ("asset_id");

CREATE TABLE IF NOT EXISTS "cmdb_access" (
    "user_id" bigint PRIMARY KEY,
    "read" boolean,
    "create" boolean,
    "edit" boolean,
    "delete" boolean,
    "import" boolean,
    "export" boolean
);

CREATE TABLE IF NOT EXISTS "cmdb_write_lock" (
    "id" bigint PRIMARY KEY,
    "revision" bigint
);

INSERT INTO "cmdb_write_lock" ("id", "revision") VALUES (1, 0) ON CONFLICT DO NOTHING;

-- SNMP collection management schema. Contains no credentials or runtime data.

CREATE TABLE IF NOT EXISTS `monitor_collector` (`id` text,`name` text,`agent_ident` text,`datasource_id` integer,`networks` TEXT,`ports` TEXT,`token_hash` text,`previous_token_hash` text,`previous_token_until` integer,`writer_user` text,`enabled` numeric,`record_version` integer,`desired_version` text,`last_served_version` text,`last_client_version` text,`last_fetched_at` integer,`client_seen_at` integer,PRIMARY KEY (`id`),CONSTRAINT `uni_monitor_collector_writer_user` UNIQUE (`writer_user`));

CREATE TABLE IF NOT EXISTS `monitor_collector_group` (`collector_id` text,`group_id` integer,PRIMARY KEY (`collector_id`,`group_id`));

CREATE TABLE IF NOT EXISTS `monitor_credential` (`id` text,`name` text,`group_id` integer,`kind` text,`ciphertext` TEXT,`key_id` text,`record_version` integer,`updated_at` integer,PRIMARY KEY (`id`));

CREATE INDEX `idx_monitor_credential_group_id` ON `monitor_credential`(`group_id`);

CREATE TABLE IF NOT EXISTS `monitor_device` (`id` text,`name` text,`ident` text,`address` text,`port` integer,`protocol` text,`group_id` integer,`collector_id` text,`credential_id` text,`profile_state` LONGTEXT,`parameters` LONGTEXT,`notify` LONGTEXT,`template_version_id` text,`interval_seconds` integer,`timeout_seconds` integer,`retries` integer,`labels` TEXT,`cmdb_id` text,`enabled` numeric,`deleted` numeric,`record_version` integer,`desired_revision` text,`publication_version` text,`withdraw_version` text,`withdraw_at` integer,`withdraw_interval_seconds` integer,`last_received_at` integer,`last_rejected_at` integer,`last_clock_error_at` integer,`created_at` integer,`updated_at` integer,`group_endpoint` text,`collector_endpoint` text,`request_key` text,`request_hash` text,PRIMARY KEY (`id`),CONSTRAINT `uni_monitor_device_ident` UNIQUE (`ident`),CONSTRAINT `uni_monitor_device_request_key` UNIQUE (`request_key`));

CREATE INDEX `idx_monitor_device_deleted` ON `monitor_device`(`deleted`);

CREATE INDEX `idx_monitor_device_credential_id` ON `monitor_device`(`credential_id`);

CREATE INDEX `idx_monitor_device_collector_id` ON `monitor_device`(`collector_id`);

CREATE INDEX `idx_monitor_device_group_id` ON `monitor_device`(`group_id`);

CREATE TABLE IF NOT EXISTS `monitor_template_version` (`id` text,`template_key` text,`version` integer,`name` text,`definition` TEXT,`digest` text,PRIMARY KEY (`id`));

CREATE TABLE IF NOT EXISTS `monitor_publication` (`id` text,`collector_id` text,`version` text,`ciphertext` TEXT,`key_id` text,`digest` text,`manifest` TEXT,`reason` text,`created_by` integer,`created_at` integer,PRIMARY KEY (`id`),CONSTRAINT `uni_monitor_publication_version` UNIQUE (`version`));

CREATE INDEX `idx_monitor_publication_collector_id` ON `monitor_publication`(`collector_id`);

CREATE TABLE IF NOT EXISTS `monitor_probe` (`id` text,`group_id` integer,`collector_id` text,`created_by` integer,`ciphertext` TEXT,`key_id` text,`revision` text,`deadline` integer,`created_at` integer,`cleanup_version` text,`cleanup_at` integer,`last_received_at` integer,`state` text,`result` text,`kind` text,`fingerprint` text,PRIMARY KEY (`id`));

CREATE INDEX `idx_monitor_probe_created_by` ON `monitor_probe`(`created_by`);

CREATE INDEX `idx_monitor_probe_collector_id` ON `monitor_probe`(`collector_id`);

CREATE INDEX `idx_monitor_probe_group_id` ON `monitor_probe`(`group_id`);

CREATE TABLE IF NOT EXISTS `monitor_audit` (`id` text,`actor_id` integer,`group_id` integer,`object_id` text,`action` text,`detail` TEXT,`publication` text,`created_at` integer,PRIMARY KEY (`id`));

CREATE INDEX `idx_monitor_audit_object_id` ON `monitor_audit`(`object_id`);

CREATE INDEX `idx_monitor_audit_group_id` ON `monitor_audit`(`group_id`);

-- Template catalog: display metadata, categories and unpublished drafts.
CREATE TABLE IF NOT EXISTS "monitor_category" ("id" varchar(36),"parent_id" varchar(36),"name" varchar(128),"sort" bigint,"disabled" boolean,"record_version" bigint,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_monitor_category_parent_id" ON "monitor_category" ("parent_id");
CREATE TABLE IF NOT EXISTS "monitor_catalog" ("component_id" bigint,"name" varchar(128),"logo" TEXT,"category_id" varchar(36),"disabled" boolean,"deleted" boolean,"draft" TEXT,"published_version_id" varchar(64),"record_version" bigint,PRIMARY KEY ("component_id"));
CREATE INDEX IF NOT EXISTS "idx_monitor_catalog_category_id" ON "monitor_catalog" ("category_id");

-- Reusable template icon materials.
CREATE TABLE IF NOT EXISTS "monitor_icon" ("id" varchar(64),"name" varchar(128),"mime" varchar(32),"data" TEXT,"size" bigint,"created_at" bigint,PRIMARY KEY ("id"));

-- Dedicated external push simulation ledger.
CREATE TABLE IF NOT EXISTS external_push_task (
    id integer PRIMARY KEY AUTOINCREMENT,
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
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ep_task_dedupe ON external_push_task (dedupe_key);
CREATE INDEX IF NOT EXISTS idx_ep_task_stream ON external_push_task (stream_key);
CREATE INDEX IF NOT EXISTS idx_ep_task_state ON external_push_task (state);
CREATE TABLE IF NOT EXISTS external_push_stream (
    stream_key varchar(64) PRIMARY KEY,
    lease_token varchar(36) NOT NULL,
    lease_until bigint NOT NULL
);
CREATE TABLE IF NOT EXISTS external_push_attempt (
    id integer PRIMARY KEY AUTOINCREMENT,
    task_id bigint NOT NULL,
    number bigint NOT NULL,
    token varchar(36) NOT NULL,
    state varchar(32) NOT NULL,
    summary varchar(1024) NOT NULL,
    started_at bigint NOT NULL,
    finished_at bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ep_attempt_task ON external_push_attempt (task_id);
CREATE TABLE IF NOT EXISTS external_push_operation (
    id integer PRIMARY KEY AUTOINCREMENT,
    task_id bigint NOT NULL,
    actor varchar(128) NOT NULL,
    action varchar(64) NOT NULL,
    reason varchar(1024) NOT NULL,
    before_state varchar(32) NOT NULL,
    after_state varchar(32) NOT NULL,
    created_at bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ep_operation_task ON external_push_operation (task_id);

-- BEGIN OPS KNOWLEDGE SCHEMA
-- Operations case and knowledge schema. Generated by go run ./cmd/ops-schema.
CREATE TABLE IF NOT EXISTS `ops_case` (`id` integer PRIMARY KEY AUTOINCREMENT,`group_id` integer NOT NULL,`severity` integer,`title` varchar(255) NOT NULL,`state` varchar(24) NOT NULL,`wait_reason` varchar(64) NOT NULL DEFAULT "",`owner_id` integer NOT NULL DEFAULT 0,`target_ident` varchar(255) NOT NULL DEFAULT "",`datasource_id` integer NOT NULL DEFAULT 0,`rule_id` integer NOT NULL DEFAULT 0,`context` TEXT,`knowledge_version_id` integer NOT NULL DEFAULT 0,`plan_id` integer NOT NULL DEFAULT 0,`revision` integer NOT NULL DEFAULT 1,`generation` integer NOT NULL DEFAULT 1,`close_type` varchar(40) NOT NULL DEFAULT "",`summary` text,`followup` text,`created_by` integer,`created_at` integer,`updated_at` integer,`closed_at` integer);
CREATE INDEX IF NOT EXISTS `idx_ops_case_created_at` ON `ops_case`(`created_at`);
CREATE INDEX IF NOT EXISTS `idx_ops_case_owner_id` ON `ops_case`(`owner_id`);
CREATE INDEX IF NOT EXISTS `idx_ops_case_group_state` ON `ops_case`(`group_id`,`state`);
CREATE TABLE IF NOT EXISTS `ops_episode` (`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`group_id` integer NOT NULL,`incident_id` varchar(64) NOT NULL,`sequence` integer,`recovered` numeric,`snapshot` TEXT,`updated_at` integer,CONSTRAINT `uni_ops_episode_incident_id` UNIQUE (`incident_id`));
CREATE INDEX IF NOT EXISTS `idx_ops_episode_group_id` ON `ops_episode`(`group_id`);
CREATE INDEX IF NOT EXISTS `idx_ops_episode_case_id` ON `ops_episode`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_inbox` (`id` integer PRIMARY KEY AUTOINCREMENT,`dispatch_id` varchar(64) NOT NULL,`incident_id` varchar(64) NOT NULL,`case_id` integer NOT NULL,`created_at` integer,CONSTRAINT `uni_ops_inbox_dispatch_id` UNIQUE (`dispatch_id`));
CREATE INDEX IF NOT EXISTS `idx_ops_inbox_incident_id` ON `ops_inbox`(`incident_id`);
CREATE INDEX IF NOT EXISTS `idx_ops_inbox_case_id` ON `ops_inbox`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_evidence` (`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`generation` integer,`kind` varchar(40) NOT NULL,`source` varchar(255) NOT NULL,`status` varchar(24) NOT NULL,`observed_at` integer,`window_start` integer,`window_end` integer,`collected_at` integer,`payload` TEXT,`sha256` varchar(64) NOT NULL,`created_by` integer);
CREATE INDEX IF NOT EXISTS `idx_ops_evidence_case_id` ON `ops_evidence`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_step` (`plan_id` integer NOT NULL DEFAULT 0,`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`generation` integer,`version_id` integer,`step_key` varchar(64) NOT NULL,`state` varchar(24) NOT NULL,`evidence_ids` TEXT,`note` text,`created_by` integer,`created_at` integer);
CREATE INDEX IF NOT EXISTS `idx_ops_step_case_id` ON `ops_step`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_audit` (`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`actor_id` integer,`action` varchar(64) NOT NULL,`detail` TEXT,`created_at` integer);
CREATE INDEX IF NOT EXISTS `idx_ops_audit_case_id` ON `ops_audit`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_action` (`plan_id` integer NOT NULL DEFAULT 0,`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`generation` integer,`version_id` integer,`kind` varchar(32) NOT NULL,`state` varchar(24) NOT NULL,`operation_key` varchar(64) NOT NULL,`baseline` varchar(64) NOT NULL,`payload` TEXT,`result` TEXT,`proposed_by` integer,`approved_by` integer,`expires_at` integer,`created_at` integer,`updated_at` integer,CONSTRAINT `uni_ops_action_operation_key` UNIQUE (`operation_key`));
CREATE INDEX IF NOT EXISTS `idx_ops_action_state` ON `ops_action`(`state`);
CREATE INDEX IF NOT EXISTS `idx_ops_action_case_id` ON `ops_action`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_verification` (`plan_id` integer NOT NULL DEFAULT 0,`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`generation` integer,`version_id` integer,`check_key` varchar(64) NOT NULL,`state` varchar(24) NOT NULL,`reason` text,`evidence_ids` TEXT,`confirmed_by` integer,`created_at` integer);
CREATE INDEX IF NOT EXISTS `idx_ops_verification_case_id` ON `ops_verification`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_run` (`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`active_case_id` integer,`user_id` integer,`state` varchar(24) NOT NULL,`fence` integer NOT NULL DEFAULT 0,`lease_until` integer,`next_run_at` integer,`attempts` integer,`mode` varchar(24) NOT NULL,`result` text,`created_at` integer,`updated_at` integer,CONSTRAINT `uni_ops_run_active_case_id` UNIQUE (`active_case_id`));
CREATE INDEX IF NOT EXISTS `idx_ops_run_state` ON `ops_run`(`state`);
CREATE INDEX IF NOT EXISTS `idx_ops_run_case_id` ON `ops_run`(`case_id`);
CREATE TABLE IF NOT EXISTS `ops_policy` (`id` integer PRIMARY KEY AUTOINCREMENT,`group_id` integer NOT NULL,`enabled` numeric,`service_user_id` integer,`auto_investigate` numeric,`rule_ids` TEXT,`revision` integer NOT NULL DEFAULT 1,`scan_at` integer,`scan_id` integer,`reconcile_at` integer,`health` varchar(255),`gap_since` integer,CONSTRAINT `uni_ops_policy_group_id` UNIQUE (`group_id`));
CREATE TABLE IF NOT EXISTS `ops_plan` (`id` integer PRIMARY KEY AUTOINCREMENT,`case_id` integer NOT NULL,`sequence` integer NOT NULL,`title` varchar(255) NOT NULL,`scope` text,`rationale` text,`payload` TEXT,`evidence_ids` TEXT,`sha256` varchar(64) NOT NULL,`generation` integer,`evidence_anchor` integer,`confirmed_generation` integer,`state` varchar(24) NOT NULL,`created_by` integer,`created_at` integer,`confirmed_by` integer,`confirmed_at` integer,`decision_note` text);
CREATE UNIQUE INDEX IF NOT EXISTS `idx_ops_plan_case_sequence` ON `ops_plan`(`case_id`,`sequence`);
CREATE TABLE IF NOT EXISTS `ops_knowledge` (`id` integer PRIMARY KEY AUTOINCREMENT,`group_id` integer NOT NULL,`title` varchar(255) NOT NULL,`draft` TEXT,`revision` integer NOT NULL DEFAULT 1,`current_version_id` integer NOT NULL DEFAULT 0,`created_by` integer,`updated_by` integer,`updated_at` integer);
CREATE INDEX IF NOT EXISTS `idx_ops_knowledge_group_id` ON `ops_knowledge`(`group_id`);
CREATE TABLE IF NOT EXISTS `ops_knowledge_version` (`id` integer PRIMARY KEY AUTOINCREMENT,`item_id` integer NOT NULL,`group_id` integer NOT NULL,`sequence` integer NOT NULL,`title` varchar(255) NOT NULL,`payload` TEXT,`sha256` varchar(64) NOT NULL,`published_by` integer,`published_at` integer,`withdrawn_at` integer,`withdraw_reason` text);
CREATE INDEX IF NOT EXISTS `idx_ops_knowledge_version_group_id` ON `ops_knowledge_version`(`group_id`);
CREATE UNIQUE INDEX IF NOT EXISTS `idx_ops_knowledge_sequence` ON `ops_knowledge_version`(`item_id`,`sequence`);
CREATE TABLE IF NOT EXISTS `ops_knowledge_source` (`id` integer PRIMARY KEY AUTOINCREMENT,`group_id` integer NOT NULL,`name` varchar(255) NOT NULL,`media_type` varchar(120) NOT NULL,`storage_key` varchar(64) NOT NULL,`sha256` varchar(64) NOT NULL,`size` integer,`description` text,`created_by` integer,`created_at` integer,CONSTRAINT `uni_ops_knowledge_source_storage_key` UNIQUE (`storage_key`));
CREATE INDEX IF NOT EXISTS `idx_ops_knowledge_source_group_id` ON `ops_knowledge_source`(`group_id`);

-- Archive knowledge automatic ingestion
-- Archive knowledge schema. Generated by go run ./cmd/knowledge-schema.

-- Environment context schema. Generated by go run ./cmd/environment-schema.
CREATE TABLE IF NOT EXISTS `environment_object` (`id` integer PRIMARY KEY AUTOINCREMENT,`group_id` integer,`name` text,`kind` text,`description` text,`revision` integer,`deleted` numeric,`updated_at` integer);
CREATE INDEX IF NOT EXISTS `idx_environment_object_deleted` ON `environment_object`(`deleted`);
CREATE INDEX IF NOT EXISTS `idx_environment_object_group_id` ON `environment_object`(`group_id`);
CREATE TABLE IF NOT EXISTS `environment_relation` (`id` integer PRIMARY KEY AUTOINCREMENT,`identity` text,`from_ref` text,`to_ref` text,`kind` text,`status` text,`from_version` text,`to_version` text,`source` text,`note` text,`valid_until` integer,`created_by` integer,`updated_by` integer,`updated_at` integer,`revision` integer,CONSTRAINT `uni_environment_relation_identity` UNIQUE (`identity`));
CREATE INDEX IF NOT EXISTS `idx_environment_relation_status` ON `environment_relation`(`status`);
CREATE INDEX IF NOT EXISTS `idx_environment_relation_to_ref` ON `environment_relation`(`to_ref`);
CREATE INDEX IF NOT EXISTS `idx_environment_relation_from_ref` ON `environment_relation`(`from_ref`);
CREATE TABLE IF NOT EXISTS `environment_change` (`id` integer PRIMARY KEY AUTOINCREMENT,`relation_id` integer,`object_ref` text,`actor_id` integer,`action` text,`detail` text,`created_at` integer);
CREATE INDEX IF NOT EXISTS `idx_environment_change_created_at` ON `environment_change`(`created_at`);
CREATE INDEX IF NOT EXISTS `idx_environment_change_object_ref` ON `environment_change`(`object_ref`);
CREATE INDEX IF NOT EXISTS `idx_environment_change_relation_id` ON `environment_change`(`relation_id`);
CREATE TABLE IF NOT EXISTS `environment_discovery` (`version_id` integer,`actor_id` integer,`state` text,`note` text,`next_run` integer,`lease_until` integer,`updated_at` integer,PRIMARY KEY (`version_id`));
CREATE INDEX IF NOT EXISTS `idx_environment_discovery_next_run` ON `environment_discovery`(`next_run`);

-- Structured Excel knowledge, immutable source versions.

-- Archive knowledge indexing and section organization.
CREATE TABLE IF NOT EXISTS `knowledge_document_version` (`id` integer PRIMARY KEY AUTOINCREMENT,`source_version_id` integer NOT NULL,`document_id` integer NOT NULL,`archive_id` integer NOT NULL,`title` varchar(255),`sequence` integer,`state` varchar(32),`markdown` TEXT,`summary` TEXT,`summary_state` varchar(32),`digest` varchar(64),`error` varchar(500),`attempts` integer,`lease` varchar(64),`lease_until` integer,`next_run` integer,`updated_at` integer,`summary_model` varchar(255) DEFAULT "",`summary_recipe` varchar(64) DEFAULT "",`parser_revision` varchar(32) DEFAULT "",`index_revision` varchar(32) DEFAULT "",CONSTRAINT `uni_knowledge_document_version_source_version_id` UNIQUE (`source_version_id`));
CREATE INDEX IF NOT EXISTS `idx_knowledge_document_version_state` ON `knowledge_document_version`(`state`);
CREATE INDEX IF NOT EXISTS `idx_knowledge_document_version_archive_id` ON `knowledge_document_version`(`archive_id`);
CREATE INDEX IF NOT EXISTS `idx_knowledge_document_version_document_id` ON `knowledge_document_version`(`document_id`);
CREATE TABLE IF NOT EXISTS `knowledge_document_section` (`id` integer PRIMARY KEY AUTOINCREMENT,`version_id` integer NOT NULL,`position` integer,`heading` varchar(255),`body` TEXT);
CREATE INDEX IF NOT EXISTS `idx_knowledge_document_section_version_id` ON `knowledge_document_section`(`version_id`);
CREATE TABLE IF NOT EXISTS `knowledge_document_workbook` (`version_id` integer,`data` TEXT,PRIMARY KEY (`version_id`));
CREATE TABLE IF NOT EXISTS `knowledge_document_term` (`term` varchar(64),`section_id` integer,`version_id` integer NOT NULL,`weight` integer NOT NULL,PRIMARY KEY (`term`,`section_id`));
CREATE INDEX IF NOT EXISTS `idx_knowledge_document_term_version_id` ON `knowledge_document_term`(`version_id`);
CREATE TABLE IF NOT EXISTS `knowledge_document_derivation` (`section_id` integer,`version_id` integer NOT NULL,`source_digest` varchar(64),`recipe` varchar(64),`model` varchar(255),`state` varchar(32),`content` TEXT,`attempts` integer,`next_run` integer,`error` varchar(500),PRIMARY KEY (`section_id`));
CREATE INDEX IF NOT EXISTS `idx_knowledge_document_derivation_version_id` ON `knowledge_document_derivation`(`version_id`);
-- Encrypted SSH operations credentials and device bindings. No key material.

CREATE TABLE IF NOT EXISTS ops_credential (
  id varchar(36) PRIMARY KEY,
  name varchar(128) NOT NULL,
  group_id bigint NOT NULL,
  disabled boolean NOT NULL DEFAULT false,
  device_only INTEGER NOT NULL DEFAULT 0,
  ciphertext text NOT NULL,
  key_id varchar(64) NOT NULL,
  record_version bigint NOT NULL,
  updated_by bigint,
  updated_at bigint
);

CREATE INDEX IF NOT EXISTS idx_ops_credential_group_id ON ops_credential (group_id);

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
  updated_at bigint
);

CREATE INDEX IF NOT EXISTS idx_ops_ssh_connection_group_id ON ops_ssh_connection (group_id);

CREATE INDEX IF NOT EXISTS idx_ops_ssh_connection_credential_id ON ops_ssh_connection (credential_id);

CREATE INDEX IF NOT EXISTS idx_ops_ssh_connection_jump_credential_id ON ops_ssh_connection (jump_credential_id);

CREATE TABLE IF NOT EXISTS ops_access_audit (
  id varchar(36) PRIMARY KEY,
  actor_id bigint,
  group_id bigint,
  object_id varchar(191),
  action varchar(48),
  created_at bigint
);

CREATE INDEX IF NOT EXISTS idx_ops_access_audit_group_id ON ops_access_audit (group_id);

-- Private topology diagrams and immutable file versions.
CREATE TABLE IF NOT EXISTS topology_diagram (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title VARCHAR(255) NOT NULL,
  site VARCHAR(100) NOT NULL,
  category VARCHAR(32) NOT NULL,
  description TEXT NOT NULL,
  revision INTEGER NOT NULL,
  latest_sequence INTEGER NOT NULL,
  latest_version_id INTEGER NOT NULL,
  current_sequence INTEGER NOT NULL,
  current_version_id INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  updated_by VARCHAR(255) NOT NULL,
  deleted INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS topology_version (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  diagram_id INTEGER NOT NULL,
  sequence INTEGER NOT NULL,
  source_key VARCHAR(36) NOT NULL,
  source_name VARCHAR(255) NOT NULL,
  source_mime VARCHAR(80) NOT NULL,
  source_size INTEGER NOT NULL,
  source_sha256 VARCHAR(64) NOT NULL,
  preview_key VARCHAR(36) NOT NULL,
  preview_name VARCHAR(255) NOT NULL,
  preview_mime VARCHAR(80) NOT NULL,
  preview_size INTEGER NOT NULL,
  preview_sha256 VARCHAR(64) NOT NULL,
  status VARCHAR(24) NOT NULL,
  claim_token VARCHAR(36) NOT NULL,
  claim_until INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  created_by VARCHAR(255) NOT NULL,
  preview_by VARCHAR(255) NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_topology_diagram_listing ON topology_diagram (deleted, updated_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_topology_diagram_sequence ON topology_version (diagram_id, sequence);
CREATE INDEX IF NOT EXISTS idx_topology_conversion ON topology_version (status, claim_until);


-- V1.7 managed site access.
CREATE TABLE IF NOT EXISTS site_access_projection (
  site_id TEXT PRIMARY KEY, version INTEGER NOT NULL, payload TEXT NOT NULL, confirmed_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS site_access_user (
  person_id TEXT PRIMARY KEY, issuer TEXT NOT NULL, subject TEXT NOT NULL,
  local_id INTEGER NOT NULL, group_id INTEGER NOT NULL DEFAULT 0, generated NUMERIC NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_site_access_user_local ON site_access_user(local_id);
CREATE TABLE IF NOT EXISTS site_access_audit (
  id INTEGER PRIMARY KEY AUTOINCREMENT, person_id TEXT NOT NULL, site_id TEXT NOT NULL,
  target_id INTEGER NOT NULL, request_id TEXT NOT NULL, "before" TEXT NOT NULL,
  "after" TEXT NOT NULL, created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS site_access_event (
  "key" VARCHAR(64) PRIMARY KEY, alert_id INTEGER NOT NULL, rule_id INTEGER NOT NULL,
  people TEXT NOT NULL, expires_at INTEGER NOT NULL, next_at INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_site_access_event_expiry ON site_access_event(expires_at);
CREATE INDEX IF NOT EXISTS idx_site_access_event_next ON site_access_event(next_at);
