# Nightingale playground

Run an editable Nightingale instance with synthetic metrics, logs and a local
Slack-compatible inbox. You do not need a Prometheus server, a Slack workspace
or an AI key. The only prerequisites are Git and Docker with Compose v2.

```sh
git clone --depth 1 https://github.com/ccfos/nightingale.git
cd nightingale/docker/compose-playground
docker compose up -d
docker compose logs -f init
```

Wait for `Playground ready`. The init container exits successfully once it has
created the demo resources. Three services stay up. Allow a minute for the
first rule evaluations, then open:

- [Nightingale](http://localhost:17000) — sign in as `root` with password
  `root.2020`. You can edit, save and test rules.
- [Local Slack inbox](http://localhost:17001) — trigger and recover incidents.
  Refresh to see messages delivered by Nightingale's Slack Webhook channel.

Both ports bind to loopback. For a port conflict, use
`N9E_PORT=18000 INBOX_PORT=18001 docker compose up -d` and adjust the URLs.
Keep this stack local. It uses example credentials and synthetic data.

## Follow a checkout failure

1. Open **Active alerts** and select **Services**. The rule
   **Playground - HTTP checkout** fires when the synthetic 5xx rate exceeds 5%.
2. Open **Dashboards → Services → HTTP checkout**. Compare the 5xx rate,
   request latency and healthy backend count. In the metrics explorer, select
   `embedded-tsdb` and query `playground_http_5xx_percent`.
3. In the log explorer, select `playground-logs` and query
   `service:http AND status:502` over the last 15 minutes.
4. In the local inbox, select **Recover · HTTP checkout**. The simulator changes
   the samples. Wait for the next evaluations and refresh the inbox to see
   the recovery message. Select **Trigger · HTTP checkout** to reproduce it.
5. Edit the rule in **Alert rules → Services**. Try a threshold of 20 instead
   of 5, use **Test fire** with **Dry run** selected, and save. Watch what
   happens to the alert. Restore the original threshold to repeat the exercise.

| Business group | Dashboard | PromQL | Initial state |
| --- | --- | --- | --- |
| Infrastructure | Host metrics | `cpu_usage_active > 85` | Firing |
| Infrastructure | Containers | `docker_container_cpu_usage_percent > 80` | Healthy |
| Database | MySQL overview | `playground_mysql_slow_queries_5m > 10` | Healthy |
| Services | HTTP checkout | `playground_http_5xx_percent > 5` | Firing |

The simulator publishes every five seconds. The four hosts, services and
incident values are generated locally. The alert engine evaluates the real
PromQL rules and posts firing and recovery notifications to
`http://mock:8080/services/playground` on the Compose network. No external
contact or webhook is configured. The inbox keeps the last 30 messages in
memory. Restarting the simulator clears it and restores the initial incidents.

## Stop, resume or reset

Nightingale uses SQLite, its embedded Prometheus-compatible TSDB and in-memory
Redis. VictoriaLogs runs on the internal network. Two project-scoped Docker
volumes keep the database, metrics and logs. No host root directory or Docker
socket is mounted.

- Run `docker compose down` to stop. Run `docker compose up -d` again to resume.
  A completion marker in the Nightingale volume keeps your edits, including
  renamed or deleted rules. You may need to sign in again.
- If setup was interrupted, inspect `docker compose logs nightingale mock init`
  and rerun `docker compose up -d`. The initializer reuses the resources it
  already created. Wait for setup to finish before changing the root password.
- To **delete all playground data and edits**, run `docker compose down -v`
  from this directory. The next start seeds a clean playground.

To change the sample workloads, see [scenarios.py](scenarios.py). For offline
tests run `python3 -B -m unittest discover -v` in this directory.
