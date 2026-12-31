"""Verify CI workflow performance and runner gating invariants."""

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


def test_go_and_coverage_use_tmpfs_and_unsynced_test_fs_without_gtk_apt():
    for name in ("go", "coverage"):
        block = job_block(name)
        assert "TMPDIR: /dev/shm" in block
        assert 'ROLECALL_UNSYNCED_TEST_FS: "1"' in block
        assert "libwebkitgtk-6.0-dev" not in block


def test_docs_only_pull_requests_gate_app_jobs():
    for name in ("go", "coverage", "nogui", "build-tools", "macos"):
        assert "needs.changes.outputs.app == 'true'" in job_condition(name)


def test_go_shards_include_mcp():
    assert "group: [screens, mcp, store, other]" in job_block("go")
