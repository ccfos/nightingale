# Local authentication upgrade

Run the matching `local-auth-mysql.sql`, `local-auth-postgres.sql` or `local-auth-sqlite.sql` as a schema administrator before starting an application account with DML-only permissions. The SQLite script upgrades the pre-feature schema once. If the database was provisioned by a preview build, check `PRAGMA table_info(configs)` and `PRAGMA table_info(local_auth_states)` and apply only missing column additions. Both tables and the unique index are in the corresponding fresh-install SQL.

During startup the application moves untrusted historical `password_policy` rows to `password_policy_archives`. Only valid policies in the current protected slot survive. The preview slot is also archived because some previews promoted untrusted rows into that slot. An administrator can inspect the original ID, key, and value in the archive and apply a reviewed policy from Site Settings. While older nodes serve traffic, route all generic configuration writes exclusively to upgraded nodes or suspend configuration changes until the upgrade completes.

## Password transport cutover

1. Keep `local_auth_states.envelope_ready` and `disable_legacy_rsa` false while any older backend can receive traffic. Upgrade the backend pool and serve the application over HTTPS with a trusted certificate. Nodes in a pool must share the same database and Redis namespace. The mixed-version transport uses legacy RSA, including its original byte representation for passwords from legacy clients.
2. After all password API traffic goes to upgraded nodes, set `envelope_ready` to true on row `id = 1`. This shared switch advertises the challenged OAEP envelope to updated clients. Short and long passwords then use the same envelope. Legacy clients can continue during their migration.
3. After retiring legacy clients, set `disable_legacy_rsa` to true. This disables bare RSA only on password endpoints, leaving other RSA consumers such as variable settings separate.
4. Before rolling back any backend, clear both flags and drain in-flight password submissions. Old backend versions can verify legacy credentials that fit legacy RSA. Accounts established with v2 and supplementary Unicode characters may require a compatible password reset before routing them to an older version. Passwords that exceed the old RSA block capacity require a reset before such a rollback.

## Commercial reporting

Stop legacy reporting initializers before cutover. Upgraded workers use a separate managed identity and token cache. Startup retires detected legacy reporting credentials by disabling the previous principal and deleting its fixed tokens. Legacy versions that enforce the disabled-user check cannot use the retired principal, even if their worker changes its password. Keep legacy reporting initializers stopped on rollback. Disable the managed renderer account in User Management to stop issuing new report sessions.
