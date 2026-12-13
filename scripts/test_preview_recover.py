import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import preview_recover as recovery


class PreviewRecoveryTest(unittest.TestCase):
    def setUp(self):
        self.binding = dict(slot=6, port=30306, role="development", instance="a"*16,
                            pid=123, startTime="123", profile="basic")

    def test_explicit_stop_stable_and_invalid_bindings_are_ignored(self):
        for changes in ({"pid": None}, {"startTime": None}, {"role": "stable"},
                        {"instance": ".."}, {"port": 30299}, {"slot": 10}):
            self.assertFalse(recovery.recover(self.binding | changes))
        self.assertTrue(recovery.eligible(self.binding))

    def test_running_gateway_is_not_replaced(self):
        with patch.object(recovery.preview, "alive", return_value=True):
            self.assertFalse(recovery.recover(self.binding))

    def test_recover_rechecks_registry_and_isolates_failures(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(recovery.preview, "STATE", Path(tmp)):
            path = Path(tmp) / "bindings.json"
            registry = {"stable": {}, "broken": self.binding, "next": self.binding | {"pid": 456}}
            path.write_text(json.dumps(registry))
            with patch.object(recovery, "recover", side_effect=[ValueError("invalid"), True]) as run:
                recovery.main()
                self.assertEqual(run.call_count, 2)
                path.write_text("{}")
                recovery.main()
                self.assertEqual(run.call_count, 2)

    def test_mismatched_instance_cannot_start(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(recovery.preview, "STATE", Path(tmp)):
            directory = recovery.preview.instance(self.binding)
            directory.mkdir(parents=True)
            (directory / "manifest.json").write_text('{"instance": "other"}')
            with patch.object(recovery.preview, "alive", return_value=False), self.assertRaises(ValueError):
                recovery.recover(self.binding)
