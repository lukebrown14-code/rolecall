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
