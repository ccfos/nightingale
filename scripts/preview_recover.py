"""Recover previously started development previews from staged artifacts on Linux."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys

import preview


def eligible(binding):
    slot = binding.get("slot")
    return (binding.get("role") == "development" and type(slot) is int and 0 <= slot <= 9
            and binding.get("port") == 30300 + slot
            and re.fullmatch("[0-9a-f]{16}", binding.get("instance", "")) is not None
            and bool(binding.get("pid") and binding.get("startTime")))


def recover(binding):
    if not eligible(binding) or preview.alive(binding):
        return False
    directory = preview.instance(binding)
    manifest = directory / "manifest.json"
    gateway = directory / "bin/gateway"
    temp = preview.runtime_temp(binding)
    data = json.loads(manifest.read_text())
    expected = {key: binding[key] for key in ("role", "instance", "port", "profile")}
    expected.update(runDir=str(directory / "run"), binary=str(directory / "run/n9e"),
                    tempDir=str(temp))
    if (any(data.get(k) != v for k, v in expected.items())
            or data.get("lanHost", "") != binding.get("lanHost", "")
            or bool(data.get("listenAll")) != bool(binding.get("listenAll"))
            or not (Path(binding["worktree"]) / "scripts/preview.py").is_file()
            or not (directory / "run/etc/config.toml").is_file()):
        raise ValueError("inconsistent preview artifacts or missing worktree")
    temp.mkdir(mode=0o700, exist_ok=True)
    if temp.is_symlink() or temp.stat().st_uid != os.getuid() or temp.stat().st_mode & 0o077:
        raise ValueError("unsafe preview temp directory")

    # The manager stops the gateway process group and removes pid/startTime under
    # the same lock. Never let systemd restart that group during stop or refresh.
    unit = f"n9e-recovered-{binding['instance']}.service"

    def main_pid():
        return int(subprocess.check_output(
            ["systemctl", "--user", "show", unit, "-p", "MainPID", "--value"], timeout=5))

    pid = main_pid()
    if not pid:
        preview.check_listeners(binding)
        subprocess.run(["systemd-run", "--user", "--quiet", "--collect", "--service-type=exec",
                        "--unit", unit, "--working-directory", str(directory), "-p", "UMask=0077",
                        "-p", f"StandardOutput=append:{directory}/preview.log", "-p", "StandardError=inherit",
                        str(gateway), str(manifest)], check=True, timeout=10)
        pid = main_pid()
    # Also handles an interrupted previous run between launch and registry write.
    start = preview.proc_identity(pid) if pid else None
    if not start or os.getpgid(pid) != pid or Path(f"/proc/{pid}/exe").resolve() != gateway:
        raise RuntimeError("gateway identity check failed")
    binding.update(pid=pid, startTime=start)
    return True


def main():
    os.umask(0o077)
    with preview.lock():
        registry = preview.bindings()
        for key, binding in registry.items():
            if key == "stable":
                continue
            try:
                if recover(binding):
                    preview.write_json(preview.STATE / "bindings.json", registry)
                    print(f"dev{binding['slot']} gateway started, pid {binding['pid']}")
            except (ValueError, KeyError, OSError, subprocess.SubprocessError, RuntimeError) as exc:
                print(f"dev{binding.get('slot')} recovery deferred: {exc}", file=sys.stderr)


if __name__ == "__main__":
    main()
