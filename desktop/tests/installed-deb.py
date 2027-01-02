"""Check Chromium isolation on the installed release app under Xvfb."""
import importlib.util
import os
import pwd
from pathlib import Path
import signal
import subprocess
import sys
import time

# The proof package uses the same checks, with a test-only Electron entry point.
spec = importlib.util.spec_from_file_location("idle_memory", Path(__file__).with_name("idle-memory.py"))
proof = importlib.util.module_from_spec(spec)
spec.loader.exec_module(proof)


def check(home, electron="/opt/rolecall/rolecall-desktop", expected_profile="rolecall", run_as=None):
    env = proof.workspace_env(home)
    drop_privileges = None
    if run_as is not None:
        account = pwd.getpwnam(run_as)
        for path in (home, *home.rglob("*")):
            os.chown(path, account.pw_uid, account.pw_gid)

        def drop_privileges():
            os.initgroups(run_as, account.pw_gid)
            os.setgid(account.pw_gid)
            os.setuid(account.pw_uid)

    with subprocess.Popen([electron], env=env, start_new_session=True,
                          preexec_fn=drop_privileges) as app:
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
                        proof.check_sandbox(app.pid, int(renderer), expected_profile)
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
    if len(sys.argv) == 2:
        check(Path(sys.argv[1]).resolve())
    elif len(sys.argv) == 4 and sys.argv[2] == "--arch":
        check(Path(sys.argv[1]).resolve(), sys.argv[3], expected_profile=None, run_as="nobody")
    else:
        sys.exit(f"usage: {sys.argv[0]} HOME [--arch ELECTRON]")
