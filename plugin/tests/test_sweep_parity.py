"""sweep.py over the recorded responses in fixtures/sweep, against the report it shares
with the Go Sweep (internal/mcp/tests/sweep_tools_test.go)."""

import importlib.util
import json
import os
import re
import shutil
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
_SPEC = importlib.util.spec_from_file_location("sweep_parity", ROOT / "plugin" / "scripts" / "sweep.py")
sw = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(sw)
PARITY = ROOT / "fixtures" / "sweep"


def normalise(report):
    """The report without what differs between runs and between the two Sweeps."""
    for pattern, replacement in (
        (r"(?m)^Raw output of .*\n\n    .*$", "<how it was run>"),
        (r"(?m)^Swept \d{4}-\d{2}-\d{2} ", "Swept <date> "),
        (r"(?m)^Scanned at .*$", "Scanned at <time>."),
        (r"\d+ days old", "<n> days old"),
        (r"bad JSON \(.*?\) \|", "bad JSON |"),
    ):
        report = re.sub(pattern, replacement, report)
    return report


def test_sweep_report_matches_the_shared_golden(tmp_path, monkeypatch):
    responses = json.loads((PARITY / "responses.json").read_text())

    def fetch(url, timeout=20, user_agent="", **_):
        reply = responses[url]
        body = json.dumps(reply["json"]) if "json" in reply else reply["text"]
        if reply["status"] >= 300:
            reason = {403: "Forbidden", 404: "Not Found", 500: "Internal Server Error"}[reply["status"]]
            raise sw.httpfetch.FetchError(
                f"{url} -- HTTP Error {reply['status']}: {reason}", status=reply["status"], body=body
            )
        return body

    monkeypatch.setattr(sw.httpfetch, "fetch", fetch)
    monkeypatch.setattr(sw, "MP_DELAY", 0)
    workspace = tmp_path / "workspace"
    shutil.copytree(PARITY / "workspace", workspace)

    sw.main(["--data", str(workspace)])

    got = normalise((workspace / "jobs" / "sweep-candidates.md").read_text())
    golden = PARITY / "report.md"
    if os.environ.get("ROLECALL_UPDATE_SWEEP_REPORT"):
        golden.write_text(got + "\n")
    assert got + "\n" == golden.read_text()
