"""Offline checks for the playground. No Docker daemon or network required."""

import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import init
import simulator
from scenarios import SCENARIOS


class PlaygroundTest(unittest.TestCase):
    def test_samples_follow_rule_thresholds(self):
        for now in range(0, 120, 5):
            for active in (set(), {"http"}, set(SCENARIOS)):
                points, logs = simulator.samples(now, active)
                self.assertEqual(len(points), 16)
                self.assertEqual(len(logs), 4)
                for key, (_, title, host, limit, panels) in SCENARIOS.items():
                    board = init.dashboard(title, panels, 42)
                    charts = json.loads(board["configs"])["panels"]
                    series = [p for p in points if p["tags"]["scenario"] == key]
                    self.assertEqual(
                        [c["targets"][0]["expr"] for c in charts],
                        [p["metric"] for p in series],
                    )
                    self.assertTrue(all(c["datasourceValue"] == 42 for c in charts))
                    self.assertEqual(series[0]["value"] > limit, key in active)
                    log = next(row for row in logs if row["host"] == host)
                    self.assertEqual(log["level"] == "error", key in active)

    def test_interrupted_setup_preserves_existing_objects(self):
        groups = []
        routes = {
            "/datasource/brief": [{"name": "embedded-tsdb", "id": 7, "identifier": "n9e-embedded-tsdb"}],
            "/user-groups": [{"name": "demo-root-group", "id": 21}],
            "/message-templates": [{"notify_channel_ident": "slackwebhook", "id": 22}],
            "/notify-channel-configs": [{"ident": "slackwebhook", "id": 23}],
            "/notify-rules": [],
            "/busi-groups?all=true": groups,
        }
        writes = []

        def api(path, data=None):
            if data is None:
                return routes.setdefault(path, [])
            writes.append(path)
            if path == "/datasource/upsert":
                routes["/datasource/brief"].append(data)
            elif path == "/busi-groups":
                groups.append(dict(data, id=len(groups) + 10))
                return groups[-1]["id"]
            elif path == "/notify-rules":
                routes[path].append(dict(data[0], id=44))
                return routes[path]
            elif path.endswith("/boards"):
                routes[path].append(data)
            elif path.endswith("/alert-rules"):
                if path == "/busi-group/10/alert-rules" and writes.count(path) == 1:
                    return {data[0]["name"]: "temporary failure"}
                routes[path].append(data[0])
                return {data[0]["name"]: ""}
            else:
                self.fail(path)

        with patch.object(init, "api", api):
            with self.assertRaisesRegex(RuntimeError, "temporary failure"):
                init.provision()
            routes["/busi-group/10/boards"][0]["configs"] = "edited"
            init.provision()
            writes.clear()
            init.provision()
        self.assertEqual(writes, [])
        self.assertEqual(len(groups), 3)
        self.assertEqual(routes["/busi-group/10/boards"][0]["configs"], "edited")
        rules = [rule for k, items in routes.items() if k.endswith("/alert-rules") for rule in items]
        self.assertEqual(len(rules), 4)
        for rule in rules:
            self.assertEqual(rule["notify_rule_ids"], [44])
            self.assertEqual(rule["datasource_queries"][0]["values"], [7])
        slack = routes["/notify-rules"][0]["notify_configs"][0]
        self.assertEqual(slack["channel_id"], 23)
        self.assertEqual(slack["template_id"], 22)
        self.assertEqual(slack["params"]["webhook_url"], "http://mock:8080/services/playground")

    def test_completed_setup_does_not_log_in_again(self):
        with tempfile.TemporaryDirectory() as tmp:
            marker = Path(tmp) / "done"
            marker.touch()
            with patch.object(init, "MARKER", marker), patch.object(init, "urlopen") as http:
                init.main()
                http.assert_not_called()

    def test_recover_and_trigger_controls(self):
        with patch.object(simulator, "incidents", {"cpu"}):
            handler = object.__new__(simulator.Handler)
            handler.path = "/toggle"
            handler.request_version = "HTTP/1.1"
            handler.wfile = io.BytesIO()
            body = b"scenario=cpu"
            handler.headers = {"Content-Length": str(len(body)), "Host": "localhost:17001"}
            with patch.object(handler, "send_error") as error:
                handler.rfile = io.BytesIO(body)
                handler.do_POST()
                error.assert_called_once_with(403)
            handler.headers["Origin"] = "http://localhost:17001"
            with patch.object(handler, "send_response"), patch.object(handler, "end_headers"):
                for expected in [False, True]:
                    handler.rfile = io.BytesIO(body)
                    handler.do_POST()
                    self.assertEqual("cpu" in simulator.incidents, expected)

    def test_local_slack_webhook(self):
        with patch.object(simulator, "messages", simulator.deque(maxlen=30)):
            handler = object.__new__(simulator.Handler)
            body = json.dumps(
                {"attachments": [{"title": "[S2] Triggered", "text": "<unsafe>"}]}
            ).encode()
            handler.path = "/services/playground"
            handler.headers = {"Content-Length": str(len(body))}
            handler.rfile = io.BytesIO(body)
            with patch.object(handler, "reply") as reply:
                handler.do_POST()
                reply.assert_called_once_with(200, "ok")
            self.assertIn("[S2] Triggered", simulator.inbox())
            self.assertIn("&lt;unsafe&gt;", simulator.inbox())
            self.assertNotIn("<unsafe>", simulator.inbox())


if __name__ == "__main__":
    unittest.main()
