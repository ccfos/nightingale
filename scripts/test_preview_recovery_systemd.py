"""Opt-in integration check using a disposable gateway, never a live preview."""
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import time
from unittest.mock import patch

import preview_recover as recovery


def main():
    p = recovery.preview
    with tempfile.TemporaryDirectory() as tmp, patch.object(p, "STATE", Path(tmp)), \
            patch.object(p, "check_listeners"):  # fixture opens no sockets
        ident = secrets.token_hex(8)
        binding = dict(instance=ident, role="development", profile="basic", port=30306, slot=6,
                       pid=99999999, startTime="1", worktree=str(Path(__file__).resolve().parents[1]))
        d = p.instance(binding)
        (d / "bin").mkdir(parents=True)
        (d / "run/etc").mkdir(parents=True)
        (d / "run/etc/config.toml").touch()
        subprocess.run(["cc", "-x", "c", "-", "-o", str(d / "bin/gateway")], check=True,
                       input=b"#include <unistd.h>\nint main(){pause();return 0;}\n")
        p.write_json(d / "manifest.json", binding | dict(tempDir=str(p.runtime_temp(binding)),
                     runDir=str(d / "run"), binary=str(d / "run/n9e")))
        path = p.STATE / "bindings.json"
        p.write_json(path, {"test": binding})
        try:
            recovery.main()
            first = p.bindings()["test"]
            assert p.alive(first)
            subprocess.run(["systemctl", "--user", "kill", "--signal=KILL",
                            f"n9e-recovered-{ident}.service"], check=True)
            time.sleep(1)
            assert not p.alive(first)
            recovery.main()
            second = p.bindings()["test"]
            assert p.alive(second) and second["pid"] != first["pid"]
            p.stop(second)
            p.write_json(path, {"test": second})
            recovery.main()
            assert "pid" not in p.bindings()["test"]
            print("isolated startup, crash recovery and manual stop passed")
        finally:
            subprocess.run(["systemctl", "--user", "stop", f"n9e-recovered-{ident}.service"],
                           stderr=subprocess.DEVNULL)
            shutil.rmtree(p.runtime_temp(binding), ignore_errors=True)


if __name__ == "__main__":
    main()
