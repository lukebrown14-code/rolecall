"""Verify v1 CI workflow performance, sharding, and runner gating invariants."""

import re
from pathlib import Path

WORKFLOW = (Path(__file__).parents[2] / ".github/workflows/go.yml").read_text(encoding="utf-8")


def job_block(name: str) -> str:
    job = re.search(rf"^  {name}:\n((?:    .*\n|\n)+)", WORKFLOW, re.M)
    assert job, f"no {name} job"
    return job[1]


def job_condition(name: str) -> str:
    condition = re.search(r"^    if: (.+)$", job_block(name), re.M)
    return condition[1] if condition else ""


def test_pull_requests_skip_macos():
    assert "github.event_name != 'pull_request'" in job_condition("macos")


def test_draft_pull_requests_skip_windows_until_ready():
    assert "!github.event.pull_request.draft" in job_condition("windows")
    assert "ready_for_review" in WORKFLOW


def test_merges_to_v1_run_every_job():
    assert "branches: [main, v1]" in WORKFLOW


def test_go_and_coverage_use_tmpfs_and_unsynced_test_fs_without_gtk_apt():
    for name in ("go", "coverage"):
        block = job_block(name)
        assert "TMPDIR: /dev/shm" in block
        assert 'ROLECALL_UNSYNCED_TEST_FS: "1"' in block
        assert "libwebkitgtk-6.0-dev" not in block


def test_windows_and_macos_use_unsynced_test_fs():
    for name in ("windows", "macos"):
        assert 'ROLECALL_UNSYNCED_TEST_FS: "1"' in job_block(name)


def test_shards_include_mcp():
    assert "group: [screens, mcp, store, upgrade, other]" in job_block("go")
    # Windows runs `store` as two groups.
    assert "group: [screens, mcp, store-internal, store-tests, upgrade, other]" in job_block("windows")
    # Four macOS machines: `other` runs the `upgrade` packages too.
    assert "group: [screens, mcp, store, other]" in job_block("macos")
    assert "scripts/ci-packages.sh upgrade" in job_block("macos")


def test_race_detector_covers_every_package_and_checkptr_is_off_only_for_sqlite():
    block = job_block("go")
    assert "-race" in block
    assert block.count("-gcflags") == 1
    assert "'-gcflags=modernc.org/...=-d=checkptr=0'" in block


def test_docs_only_pull_requests_gate_app_jobs():
    for name in ("go", "coverage", "nogui", "build-tools", "windows", "macos"):
        assert "needs.changes.outputs.app == 'true'" in job_condition(name)


def test_go_never_reuses_test_results():
    commands = [line for line in WORKFLOW.splitlines() if re.search(r"\bgo test ", line) and not line.lstrip().startswith("#")]
    assert commands
    assert all("-count=1" in line for line in commands)


def test_arch_tester_packages_require_manual_opt_in():
    assert re.search(r"^  workflow_dispatch:\n    inputs:\n      arch_packages:\n(?:        .*\n)*?        default: false$", WORKFLOW, re.M)
    assert job_condition("linux-arch") == "github.event_name == 'workflow_dispatch' && inputs.arch_packages"
    block = job_block("linux-arch")
    assert "runner: ubuntu-24.04\n            arch: amd64" in block
    assert "runner: ubuntu-24.04-arm\n            arch: arm64" in block
    assert "name: tester-rolecall-arch-${{ matrix.arch }}" in block
    assert "run: scripts/arch-runner.sh" in block
