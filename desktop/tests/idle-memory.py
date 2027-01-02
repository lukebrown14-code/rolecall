"""Measure the installed test package under Xvfb on a disposable Ubuntu runner."""
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import time

ELECTRON = "/opt/rolecall-506/rolecall-electron"
GO = "/opt/rolecall-506/rolecall"
LIMIT_MIB = 350


def root_output(*args):
    # Chromium makes its renderer non-dumpable, so ordinary reads can fail.
    return subprocess.check_output(["sudo", "-n", *args], text=True).strip()


def fields(content):
    return dict(line.split(":", 1) for line in content.splitlines() if ":" in line)


def check_sandbox(browser, renderer, expected_profile):
    if expected_profile is None:
        profile = "not checked"
        read_proc = lambda path: Path(path).read_text()
        read_link = lambda *paths: subprocess.check_output(["readlink", *paths], text=True)
    else:
        profile = root_output("cat", f"/proc/{browser}/attr/current")
        read_proc = lambda path: root_output("cat", path)
        read_link = lambda *paths: root_output("readlink", *paths)
        assert profile.startswith(f"{expected_profile} "), f"Wrong AppArmor profile: {profile}"
    browser_status = fields(read_proc(f"/proc/{browser}/status"))
    renderer_status = fields(read_proc(f"/proc/{renderer}/status"))
    assert renderer_status["Seccomp"].strip() == "2", "Renderer lacks a seccomp filter"
    assert int(renderer_status["Seccomp_filters"]) > int(browser_status["Seccomp_filters"]), (
        "Renderer lacks a Chromium seccomp filter"
    )
    assert renderer_status["NoNewPrivs"].strip() == "1", "Renderer can gain privileges"
    namespaces = {}
    for kind in ("user", "pid", "net"):
        outer, inner = read_link(f"/proc/{browser}/ns/{kind}", f"/proc/{renderer}/ns/{kind}").splitlines()
        assert outer != inner, f"Renderer shares browser's {kind} namespace"
        namespaces[kind] = [outer, inner]
    print("Sandbox:", json.dumps({
        "profile": profile,
        "seccomp": renderer_status["Seccomp"].strip(),
        "filters_browser_renderer": [int(browser_status["Seccomp_filters"]), int(renderer_status["Seccomp_filters"])],
        "no_new_privs": renderer_status["NoNewPrivs"].strip(),
        "namespaces_browser_renderer": namespaces,
    }), flush=True)


def snapshot(browser, renderer, home):
    rows = subprocess.check_output(["ps", "-e", "-o", "pid=,ppid=,sid=,args="], text=True)
    processes = {}
    for row in rows.splitlines():
        pid, parent, session, command = row.split(maxsplit=3)
        processes[int(pid)] = (int(parent), int(session), command)
    family = {browser}
    while True:
        children = {
            pid for pid, (parent, session, command) in processes.items()
            if parent in family or session == browser
            or (command.startswith("/opt/rolecall-506/") and str(home) in command)
        }
        if children <= family:
            break
        family |= children

    assert renderer in family, "Today renderer missing from the process tree"
    assert any(processes[pid][2].split()[:2] == [GO, "desktop-pipe"] for pid in family), "Go child missing"
    check_sandbox(browser, renderer, "rolecall-506")

    pss = swapped = 0
    for pid in sorted(family):
        memory = fields(root_output("cat", f"/proc/{pid}/smaps_rollup"))
        private_share = int(memory["Pss"].split()[0])
        swap_share = int(memory["SwapPss"].split()[0])
        pss += private_share
        swapped += swap_share
        command = processes[pid][2].split()
        role = next((arg.removeprefix("--type=") for arg in command if arg.startswith("--type=")), "")
        print(f"  pid={pid} {role or Path(command[0]).name} PSS={private_share} KiB SwapPss={swap_share} KiB", flush=True)
    return pss / 1024, swapped / 1024


def workspace_env(home):
    shutil.copytree("examples/workspace", home / "workspace")
    config = home / "config" / "rolecall"
    config.mkdir(parents=True)
    (config / "config.toml").write_text(f"workspace = {json.dumps(str(home / 'workspace'))}\n")
    env = os.environ | {
        "HOME": str(home),
        "XDG_CONFIG_HOME": str(home / "config"),
        "XDG_CACHE_HOME": str(home / "cache"),
        "XDG_DATA_HOME": str(home / "share"),
        "XDG_STATE_HOME": str(home / "state"),
    }
    assert not {"ELECTRON_DISABLE_SANDBOX", "ROLECALL_TEST_NO_SANDBOX", "CHROME_DEVEL_SANDBOX"} & env.keys()
    return env


def measure(home, compare_acceleration_on):
    ready = home / "ready.json"
    env = workspace_env(home) | {
        "ROLECALL_TEST_IDLE": str(ready),
    }
    if compare_acceleration_on:
        env["ROLECALL_TEST_ENABLE_GPU"] = "1"
    started = time.monotonic()
    with subprocess.Popen([ELECTRON], env=env, stdin=subprocess.PIPE, start_new_session=True) as app:
        try:
            while app.poll() is None and time.monotonic() - started < 20:
                time.sleep(0.1)
            assert app.poll() is None, f"Electron exited before sampling (status {app.returncode})"
            assert ready.is_file(), "Today was not ready at the 20-second sample"
            proof = json.loads(ready.read_text())
            print(f"GPU compositing: {proof['compositing']}", flush=True)
            pss, swap = snapshot(app.pid, proof["renderer"], home)
            app.stdin.write(b"\n")
            app.stdin.flush()
            assert app.wait(timeout=10) == 0, "Electron did not close cleanly"
            return pss, swap
        finally:
            if app.poll() is None:
                app.kill()


def main(scratch):
    smoke_env = workspace_env(scratch / "smoke")
    subprocess.run([ELECTRON], env=smoke_env, timeout=90, check=True)
    results = {"off": [], "on": []}
    for run in range(1, 6):
        for mode, samples in results.items():
            print(f"Run {run}, acceleration {mode}", flush=True)
            pss, swap = measure(scratch / f"{mode}-{run}", mode == "on")
            samples.append(pss + swap)
            print(f"Total PSS {pss:.2f} + SwapPss {swap:.2f} = {pss + swap:.2f} MiB", flush=True)

    for mode, samples in results.items():
        print(f"Acceleration {mode}: median {statistics.median(samples):.2f} MiB, "
              f"range {min(samples):.2f}–{max(samples):.2f} MiB", flush=True)
    if max(results["off"]) > LIMIT_MIB:
        sys.exit(f"The shipped default exceeded the {LIMIT_MIB} MiB limit")


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve())
