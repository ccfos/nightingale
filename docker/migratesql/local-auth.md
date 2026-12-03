# Local authentication upgrade

Run the matching `local-auth-mysql.sql`, `local-auth-postgres.sql` or `local-auth-sqlite.sql` as a schema administrator before starting an application account with DML-only permissions. The SQLite script upgrades the pre-feature schema once. If the database was provisioned by a preview build, check `PRAGMA table_info(configs)` and `PRAGMA table_info(local_auth_states)` and apply only missing column additions. Both tables and the unique index are in the corresponding fresh-install SQL.

During startup the application moves untrusted historical `password_policy` rows to `password_policy_archives`. Only valid policies in the current protected slot survive. The preview slot is also archived because some previews promoted untrusted rows into that slot. An administrator can inspect the original ID, key, and value in the archive and apply a reviewed policy from Site Settings. While older nodes serve traffic, route all generic configuration writes exclusively to upgraded nodes or suspend configuration changes until the upgrade completes.

## Password transport cutover

1. Leave `local_auth_states.envelope_v3_ready` false until all password traffic goes to upgraded backends. The preview `envelope_ready` flag does not enable v3. Serve the application over HTTPS with a trusted certificate.
2. For an instance pool, use the same database and durable Redis namespace. Use a Redis configuration that preserves writes across restart and does not evict replay state. Embedded Redis is local to the process, so its challenges require the same instance and are invalid after it restarts.
3. Once the pool supports v3, set `envelope_v3_ready` to true on row `id = 1`. The updated browser then uses the one-time OAEP envelope for both short and long passwords. On an upgraded server bare RSA is available for login only, so plan a pause in RSA-enabled credential changes until v3 is ready.
4. After retiring legacy login clients, set `disable_legacy_rsa` to true. This flag remains in force even if v3 is unavailable. Other uses of RSA, such as variable settings, keep their existing protocol.
5. Plan changes to both flags and drain in-flight submissions before returning traffic to an older version. A controlled legacy-login rollback requires explicitly permitting legacy RSA. Credentials created with v3 may need a compatible reset if they use supplementary Unicode or exceed the old RSA capacity.

If a preview created singular tables, do not copy their transport flags. The plural tables are authoritative and the new v3 flag starts disabled.

## Commercial reporting

Stop preview and legacy report initializers before enabling the upgraded renderer. It uses a managed identity and a separate cache and can authenticate only to the read-only dashboard, alert and datasource resources used for rendering.

Startup retires detected legacy principals, including disabled ones, and removes their fixed tokens. If retiring a principal would remove the last interactive administrator, establish another such administrator before retrying the upgrade.

If a human account already uses the default renderer name, preserve it and set `local_auth_states.report_username` on row `id = 1` to an unused name before restarting. An existing managed binding keeps its account. A disabled legacy renderer sets `report_stopped` to true. To resume intentionally, clear that flag and enable the managed renderer if one already exists, or restart to provision it.
