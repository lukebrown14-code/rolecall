"""scripts/check-release-blockers.sh with a stand-in for gh."""

import os
import subprocess
from pathlib import Path

import pytest

SCRIPT = Path(__file__).resolve().parents[1] / "check-release-blockers.sh"

FAKE_GH = """#!/bin/sh
case "$1" in
label) printf '%s' "$FAKE_LABELS"; exit "${FAKE_LABEL_STATUS:-0}" ;;
issue) printf '%s' "$FAKE_ISSUES"; exit "${FAKE_ISSUE_STATUS:-0}" ;;
esac
exit 9
"""


def run(tmp_path, **fake):
    gh = tmp_path / "gh"
    gh.write_text(FAKE_GH)
    gh.chmod(0o755)
    env = {**os.environ, "PATH": f"{tmp_path}{os.pathsep}{os.environ['PATH']}"}
    env |= {"FAKE_LABELS": "release-blocker\n", "FAKE_ISSUES": "", **fake}
    return subprocess.run([str(SCRIPT)], env=env, capture_output=True, text=True, check=False)


def test_passes_with_no_open_blocker(tmp_path):
    result = run(tmp_path)
    assert result.returncode == 0, result.stderr
    assert "no open release-blocker issues" in result.stdout


def test_names_each_open_blocker(tmp_path):
    result = run(tmp_path, FAKE_ISSUES="#7 Try it in real clients\n#9 Write the notes\n")
    assert result.returncode == 1
    assert "#7 Try it in real clients" in result.stderr
    assert "#9 Write the notes" in result.stderr


@pytest.mark.parametrize(
    "fake",
    [
        {"FAKE_LABELS": ""},
        {"FAKE_LABELS": "not-a-release-blocker\n"},
        {"FAKE_LABELS": "", "FAKE_LABEL_STATUS": "1"},
        {"FAKE_ISSUE_STATUS": "1"},
    ],
    ids=["label missing", "only a similar label", "labels unreadable", "issues unreadable"],
)
def test_fails_when_it_cannot_tell(tmp_path, fake):
    result = run(tmp_path, **fake)
    assert result.returncode != 0
    assert "no open" not in result.stdout
