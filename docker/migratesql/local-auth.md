# Local authentication upgrade

Run the matching `local-auth-mysql.sql`, `local-auth-postgres.sql` or `local-auth-sqlite.sql` as a schema administrator before starting an application account with DML-only permissions. The SQLite script upgrades the pre-feature schema once. If the database was provisioned by a preview build, check `PRAGMA table_info(configs)` and `PRAGMA table_info(local_auth_states)` and apply only missing column additions. Both tables and the unique index are in the corresponding fresh-install SQL.

During startup the application moves untrusted historical `password_policy` rows to `password_policy_archives`. Policies in the current protected slot stay in place. Empty or invalid values require repair in Site Settings and block local password writes until repaired. The preview slot is also archived because some previews promoted untrusted rows into that slot. An administrator can inspect the original ID, key, and value in the archive and apply a reviewed policy from Site Settings. While older nodes serve traffic, route all generic configuration writes exclusively to upgraded nodes or suspend configuration changes until the upgrade completes.

## Password transport cutover

1. Leave `local_auth_states.envelope_v3_ready` false until all password traffic goes to upgraded backends. The preview `envelope_ready` flag does not enable v3. Serve the application over HTTPS with a trusted certificate.
2. For an instance pool, use the same database and durable Redis namespace. Use a Redis configuration that preserves writes across restart and does not evict replay state. Embedded Redis is local to the process, so its challenges require the same instance and are invalid after it restarts.
3. Once the pool supports v3, set `envelope_v3_ready` to true on row `id = 1`. The updated browser then uses the one-time OAEP envelope for both short and long passwords. On an upgraded server bare RSA is available for login only, so plan a pause in RSA-enabled credential changes until v3 is ready.
4. After retiring legacy login clients, set `disable_legacy_rsa` to true. This flag remains in force even if v3 is unavailable. Other uses of RSA, such as variable settings, keep their existing protocol.
5. Plan changes to both flags and drain in-flight submissions before returning traffic to an older version. A controlled legacy-login rollback requires explicitly permitting legacy RSA. Credentials created with v3 may need a compatible reset if they use supplementary Unicode or exceed the old RSA capacity.

If a preview created singular tables, do not copy their transport flags. The plural tables are authoritative and the new v3 flag starts disabled.

Keep challenge issuance and submission on the same release during rollout. The Redis-clock release uses a new challenge signing scope. An in-flight challenge from an older backend needs to be fetched again, even though the client envelope format stays at v3.

The login and authenticated-write replay pools each have 16 Redis shards. Configure the same `[HTTP.RSA]` values on all nodes. `LoginReplayEntriesPerShard` defaults to 4096 and `WriteReplayEntriesPerShard` defaults to 1024. Size each pool for its total submissions over a 90-second window. Prometheus exposes `n9e_password_challenge_replay_capacity` and `n9e_password_transport_rejections_total` per pool. If login requests pass through trusted proxies, configure their CIDRs in `TrustedLoginProxies` and have those proxies maintain the `X-Forwarded-For` chain. Otherwise source limits use the immediate peer.

## Signing key rotation

The server generates independent session and built-in MCP OAuth signing keys in `local_auth_states` when their signing keys are unset. It no longer signs with the historical `configs.jwt_signing_key` value. During the upgrade, drain older auth backends before serving authentication from the new pool. Users on the old fallback key need to sign in again. MCP clients using the former derived key need to register and authorize again. Rotate any explicitly configured key that previously reused the exposed value. Re-enter Categraf credentials and reconnect outbound MCP OAuth connections if their saved credentials were encrypted with the old fallback session key.

## Commercial reporting

Stop preview and legacy report initializers before enabling the upgraded renderer. It uses a managed identity and a separate cache and can authenticate only to the read-only dashboard, alert and datasource resources used for rendering.

Startup retires detected legacy principals, including disabled ones, and removes their fixed tokens. A persistent retirement marker immediately revokes their session and OAuth access. If retiring a principal would remove the last interactive administrator, establish another such administrator before retrying the upgrade.

If a human account already uses the default renderer name, preserve it and set `local_auth_states.report_username` on row `id = 1` to an unused name before restarting. Leading and trailing whitespace is ignored. The bootstrap name `root` and legacy renderer names are reserved. An existing managed binding keeps its account. A disabled legacy renderer sets `report_stopped` to true. To resume intentionally, clear that flag and enable the managed renderer if one already exists, or restart to provision it.


Report publishers, scheduled reports, and alert screenshot senders must use the same `[HTTP.JWTAuth].RedisKeyPrefix` within a deployment. For managed credentials on remote screenshots, set `[Global].Domain` to the trusted application URL, including the frontend subpath if applicable. Upgrade the remote shot service alongside its callers so it scopes the bearer to same-origin API fetches.
