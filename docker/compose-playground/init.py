"""Seed a fresh playground through Nightingale's own HTTP APIs."""

import json
import time
from http.client import HTTPException
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

from scenarios import SCENARIOS

MARKER = Path("/state/playground.initialized")
LOGS = "http://victorialogs:9428"
token = None


def api(path, body=None, *, method=None):
    headers = {"Content-Type": "application/json", "X-Language": "en_US"}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None if body is None else json.dumps(body).encode()
    request = Request("http://nightingale:17000/api/n9e" + path, data, headers, method=method)
    with urlopen(request, timeout=10) as response:
        result = json.load(response)
    # Datasource management uses a different response envelope.
    error = result.get("error") or result.get("err")
    if error:
        raise RuntimeError(f"{path}: {error}")
    return result.get("dat", result.get("data"))


def find(items, key, value):
    return next((item for item in items or [] if item[key] == value), None)


def dashboard(title, panels, source):
    charts = []
    for i, (label, expr, _, _) in enumerate(panels):
        key = str(i + 1)
        charts.append(
            {
                "id": key,
                "name": label,
                "type": "timeseries",
                "version": "3.0.0",
                "layout": {"i": key, "x": i % 2 * 12, "y": i // 2 * 8, "w": 12, "h": 8},
                "datasourceCate": "prometheus",
                "datasourceValue": source,
                "targets": [{"refId": "A", "expr": expr, "legend": "{{ident}}", "step": 5}],
                "options": {"standardOptions": {"decimals": 1}},
            }
        )
    return {
        "name": title,
        "tags": "playground",
        "configs": json.dumps({"version": "3.0.0", "panels": charts, "var": []}),
    }


def ensure_dashboard(base, title, panels, source):
    existing = find(api(base + "/boards"), "name", title)
    if not existing:
        api(base + "/boards", dashboard(title, panels, source))
        return
    # Creation writes the board and its payload separately. Only the detail API returns configs.
    path = f"/board/{existing['id']}"
    if not api(path)["configs"]:
        configs = dashboard(title, panels, source)["configs"]
        api(path + "/configs", {"configs": configs}, method="PUT")


def notification_rule(team):
    name = "Playground Slack inbox"
    existing = find(api("/notify-rules"), "name", name)
    if existing:
        return existing["id"]
    channel = find(api("/notify-channel-configs"), "ident", "slackwebhook")
    template = find(api("/message-templates"), "notify_channel_ident", "slackwebhook")
    if not channel or not template:
        raise RuntimeError("Waiting for the built-in Slack channel and template")
    config = {
        "channel_id": channel["id"],
        "template_id": template["id"],
        "severities": [1, 2, 3],
        "params": {"webhook_url": "http://mock:8080/services/playground", "bot_name": "Local inbox"},
    }
    created = api(
        "/notify-rules",
        [
            {
                "name": name,
                "enable": True,
                "user_group_ids": [team],
                "notify_configs": [config],
            }
        ],
    )
    return created[0]["id"]


def provision():
    sources = api("/datasource/brief")
    metrics = find(sources, "identifier", "n9e-embedded-tsdb")
    if not metrics:
        raise RuntimeError("Waiting for embedded-tsdb")
    if not find(sources, "name", "playground-logs"):
        api(
            "/datasource/upsert",
            {
                "name": "playground-logs",
                "plugin_type": "victorialogs",
                "plugin_type_name": "VictoriaLogs",
                "category": "logging",
                "status": "enabled",
                "cluster_name": "default",
                "settings": {
                    "victorialogs.addr": LOGS,
                    "victorialogs.timeout": 10000,
                    "victorialogs.max_query_rows": 500,
                    "victorialogs.cluster_name": "default",
                },
            },
        )

    owner = find(api("/user-groups"), "name", "demo-root-group")
    if not owner:
        raise RuntimeError("Missing the default Nightingale team")
    team = owner["id"]
    notify = notification_rule(team)
    groups = {group["name"]: group["id"] for group in api("/busi-groups?all=true")}
    for key, (group, title, host, limit, panels) in SCENARIOS.items():
        if group not in groups:
            groups[group] = api(
                "/busi-groups",
                {
                    "name": group,
                    "members": [{"user_group_id": team, "perm_flag": "rw"}],
                },
            )
        base = f"/busi-group/{groups[group]}"
        ensure_dashboard(base, title, panels, metrics["id"])
        name = "Playground - " + title
        if not find(api(base + "/alert-rules"), "name", name):
            query = {"prom_ql": f'{panels[0][1]}{{scenario="{key}"}} > {limit}', "severity": 2}
            rule = {
                "name": name,
                "cate": "prometheus",
                "prod": "metric",
                "severity": 2,
                "datasource_queries": [{"match_type": 0, "op": "in", "values": [metrics["id"]]}],
                "rule_config": {"queries": [query]},
                "prom_eval_interval": 10,
                "notify_version": 1,
                "notify_rule_ids": [notify],
                "notify_recovered": 1,
                "notify_repeat_step": 30,
                "annotations": {
                    "summary": f"{panels[0][0]} above {limit} on {host}",
                    "action": "Inspect the dashboard, then recover the incident in the local inbox.",
                },
            }
            errors = api(base + "/alert-rules", [rule])
            if errors[name]:
                raise RuntimeError(errors[name])
        print(f"Ready: {group} / {title}")


def main():
    global token
    if MARKER.exists():
        print("Playground already initialized. Keeping your changes.")
        return
    for attempt in range(60):
        try:
            with urlopen("http://mock:8080/ready", timeout=3):
                pass
            if token is None:
                login = api("/auth/login", {"username": "root", "password": "root.2020"})
                token = login["access_token"]
            provision()
            MARKER.touch()
            print("Playground ready. Allow time for rule evaluation and delivery.")
            break
        except (OSError, HTTPException, json.JSONDecodeError, RuntimeError) as error:
            if isinstance(error, HTTPError) and error.code == 401:
                token = None
            if attempt == 59:
                raise
            print(f"Waiting for playground services ({error})")
            time.sleep(3)


if __name__ == "__main__":
    main()
