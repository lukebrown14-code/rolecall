"""Check Chromium isolation on the installed release app under Xvfb."""
import importlib.util
import os
from pathlib import Path
import signal
import subprocess
import sys
import time

# The proof package uses the same checks, with a test-only Electron entry point.
spec = importlib.util.spec_from_file_location("idle_memory", Path(__file__).with_name("idle-memory.py"))
proof = importlib.util.module_from_spec(spec)
spec.loader.exec_module(proof)


def check(home):
    env = proof.workspace_env(home)
    with subprocess.Popen(["/opt/rolecall/rolecall-desktop"], env=env, start_new_session=True) as app:
        try:
            deadline = time.monotonic() + 45
            while time.monotonic() < deadline:
                assert app.poll() is None, f"Rolecall exited during startup: {app.returncode}"
                tree = subprocess.check_output(["ps", "-s", str(app.pid), "-o", "pid=,args="], text=True)
                children = [line.split() for line in tree.splitlines()]
                renderers = [pid for pid, *args in children if "--type=renderer" in args]
                # The example Workspace starts in file form. The production Go peer opens
                # and imports it only after agreeing on the version with Electron.
                database = home / "workspace" / "rolecall.sqlite"
                if renderers and database.is_file():
                    for renderer in renderers:
                        proof.check_sandbox(app.pid, int(renderer), "rolecall")
                    return
                time.sleep(0.2)
            raise AssertionError("Rolecall never opened the example Workspace with a sandboxed renderer")
        finally:
            try:
                os.killpg(app.pid, signal.SIGTERM)
                app.wait(timeout=10)
            except ProcessLookupError:
                pass
            except subprocess.TimeoutExpired:
                os.killpg(app.pid, signal.SIGKILL)


if __name__ == "__main__":
    check(Path(sys.argv[1]).resolve())
