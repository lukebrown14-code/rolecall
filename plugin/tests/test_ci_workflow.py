"""Which events start the slow CI jobs."""

import re
from pathlib import Path

WORKFLOW = (Path(__file__).parents[2] / ".github/workflows/go.yml").read_text(encoding="utf-8")


def job_condition(name: str) -> str:
    job = re.search(rf"^  {name}:\n((?:    .*\n|\n)+)", WORKFLOW, re.M)
    assert job, f"no {name} job"
    condition = re.search(r"^    if: (.+)$", job[1], re.M)
    return condition[1] if condition else ""


def test_pull_requests_skip_macos():
    assert "github.event_name != 'pull_request'" in job_condition("macos")


def test_draft_pull_requests_skip_windows_until_ready():
    assert "!github.event.pull_request.draft" in job_condition("windows")
    assert "ready_for_review" in WORKFLOW


def test_merges_to_v1_run_every_job():
    assert "branches: [main, v1]" in WORKFLOW
