"""Generate synthetic telemetry and receive Nightingale's Slack webhook locally."""

import json
import math
import time
from collections import deque
from datetime import datetime, timezone
from html import escape
from http.client import HTTPException
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Event, Lock, Thread
from urllib.request import Request, urlopen

from scenarios import SCENARIOS

N9E = "http://nightingale:17000"
INSERT = "http://victorialogs:9428/insert/jsonline?_stream_fields=service,host"
ready = Event()
lock = Lock()
incidents = {"cpu", "http"}
messages = deque(maxlen=30)


def samples(now, firing):
    metrics, logs = [], []
    for key, (_, _, host, _, panels) in SCENARIOS.items():
        active = key in firing
        start = len(metrics)
        for i, (_, name, normal, high) in enumerate(panels):
            value = high if active else normal
            if not name.startswith("docker_n_"):
                value = round(value * (1 + 0.05 * math.sin(now / 17 + i)), 2)
            metrics.append(
                {
                    "metric": name,
                    "timestamp": now,
                    "value": value,
                    "tags": {"ident": host, "scenario": key},
                }
            )
        logs.append(
            {
                "_time": datetime.fromtimestamp(now, timezone.utc).isoformat(),
                "_msg": f"{panels[0][0]} = {metrics[start]['value']}",
                "service": key,
                "host": host,
                "level": "error" if active else "info",
                **({"status": 502 if active else 200, "path": "/checkout"} if key == "http" else {}),
            }
        )
    return metrics, logs


def heartbeats(batch, firing):
    values = {(p["tags"]["ident"], p["metric"]): p["value"] for p in batch}
    for key, (_, _, host, _, panels) in SCENARIOS.items():
        if key in ("cpu", "container"):
            cpu = values[host, panels[0][1]]
            memory = values[host, panels[1][1]]
        else:
            # The MySQL and HTTP dashboards have no resource metrics.
            cpu, memory = (65, 70) if key in firing else (25, 40)
        yield {
            "hostname": host,
            "os": "linux",
            "unixtime": time.time_ns() // 1_000_000,
            "cpu_num": 4,
            "cpu_util": cpu,
            "mem_util": memory,
            "agent_version": "playground",
            "global_labels": {"scenario": key},
        }


def post(url, data, content_type="application/json"):
    req = Request(url, data, {"Content-Type": content_type})
    with urlopen(req, timeout=5) as response:
        return response.read()


def publish():
    heartbeat_at = 0
    while True:
        now = int(time.time())
        with lock:
            active = incidents.copy()
        batch, logs = samples(now, active)
        try:
            result = json.loads(post(N9E + "/opentsdb/put", json.dumps(batch).encode()))
            if result.get("succ") != len(batch):
                raise ValueError("Not all metric samples were accepted")
            lines = "".join(json.dumps(row) + "\n" for row in logs)
            post(INSERT, lines.encode(), "application/stream+json")
            if now >= heartbeat_at:
                for host in heartbeats(batch, active):
                    post(N9E + "/v1/n9e/heartbeat", json.dumps(host).encode())
                heartbeat_at = now + 15
            ready.set()
        except (OSError, HTTPException, ValueError) as error:
            ready.clear()
            heartbeat_at = 0
            print(f"Retrying telemetry delivery: {error}")
        time.sleep(5)


def inbox():
    with lock:
        active = incidents.copy()
        cards = list(messages)
    controls = ""
    for key, (_, title, _, _, _) in SCENARIOS.items():
        action = "Recover" if key in active else "Trigger"
        controls += f'<button name="scenario" value="{key}">{action} · {title}</button>'
    feed = "".join(
        f"<article><small>{stamp}</small><h3>{escape(title)}</h3><pre>{escape(text)}</pre></article>"
        for stamp, title, text in cards
    )
    return f"""<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Playground · Local Slack inbox</title>
<style>
body{{max-width:780px;margin:5vh auto;padding:16px;background:#f4f6fa;color:#202d40;font:16px/1.5 system-ui}}
article,button{{border:1px solid #d7dfec;background:white;border-radius:10px;padding:14px;margin:5px 4px}}
button{{cursor:pointer;color:#513bbe;font-weight:600}}button:hover{{background:#ede9fe}}
pre{{white-space:pre-wrap;overflow-wrap:anywhere}}small{{color:#596980}}
</style>
<h1>Local Slack inbox</h1>
<p>These controls change synthetic data. Nightingale evaluates your rules and delivers
firing and recovery messages here. No Slack account is required.</p>
<form method="post" action="/toggle">{controls}</form>
<p><a href="/">Refresh inbox</a> · Latest 30 messages · UTC</p>
{feed or "<p>Waiting for the first webhook. Initial rule evaluation can take a minute.</p>"}
</html>"""


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        # Keep the readiness probe out of the logs.
        if getattr(self, "path", None) != "/ready":
            super().log_message(fmt, *args)

    def reply(self, code, body, mime="text/plain"):
        self.send_response(code)
        self.send_header("Content-Type", mime + "; charset=utf-8")
        self.send_header(
            "Content-Security-Policy",
            "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; form-action 'self'",
        )
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body.encode())

    timeout = 10

    def do_GET(self):
        if self.path == "/ready":
            if ready.is_set():
                return self.reply(200, "ready")
            return self.reply(503, "waiting")
        if self.path == "/":
            return self.reply(200, inbox(), "text/html")
        self.send_error(404)

    def do_POST(self):
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 < size <= 262144:
                return self.send_error(413)
            body = self.rfile.read(size)
            if self.path == "/toggle":
                if self.headers.get("Origin") != "http://" + self.headers.get("Host", ""):
                    return self.send_error(403)
                key = body.decode().removeprefix("scenario=")
                if key not in SCENARIOS:
                    return self.send_error(400)
                with lock:
                    incidents.symmetric_difference_update([key])
                self.send_response(303)
                self.send_header("Location", "/")
                self.end_headers()
                return
            if self.path != "/services/playground":
                return self.send_error(404)
            card = json.loads(body)["attachments"][0]
            title, text = card["title"], card.get("text", "")
            if not isinstance(title, str) or not isinstance(text, str):
                return self.send_error(400)
        except (ValueError, KeyError, IndexError, TypeError, AttributeError):
            return self.send_error(400)
        with lock:
            messages.appendleft((datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S"), title, text))
        self.reply(200, "ok")


if __name__ == "__main__":
    Thread(target=publish, daemon=True).start()
    ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
