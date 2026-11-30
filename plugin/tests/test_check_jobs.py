"""check-jobs.py reports broken Application folders and writes nothing."""

import json

from conftest import ROOT, run_script

SCRIPT = ROOT / "plugin" / "scripts" / "check-jobs.py"
META = "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n{extra}status_log: []\n"


def make(workspace, name, jd=None, extra="", meta=True):
    folder = workspace / "jobs" / "SWE" / name
    folder.mkdir(parents=True)
    if meta:
        (folder / "meta.yml").write_text(META.format(extra=extra))
    if jd is not None:
        (folder / "jd.md").write_text(jd)
    return folder


def snapshot(workspace):
    return {p: p.read_bytes() for p in workspace.rglob("*") if p.is_file()}


def test_reports_orphans_empty_ads_and_verdicts_without_an_ad(tmp_path):
    workspace = tmp_path / "workspace"
    make(workspace, "fine", jd="The ad\n", extra='fit: "Good"\n')
    make(workspace, "orphan", jd="The ad\n", meta=False)
    make(workspace, "empty", jd="  \n")
    make(workspace, "judged-blind", jd="", extra='fit: "Strong"\n')
    make(workspace, "no-jd")
    (workspace / "jobs" / "_archive" / "old").mkdir(parents=True)
    (workspace / "jobs" / "manual-sweeps").mkdir()
    before = snapshot(workspace)

    result = run_script(workspace, SCRIPT, "--json")

    assert result.returncode == 1, result.stderr
    found = {entry["folder"]: entry["problem"] for entry in json.loads(result.stdout)}
    assert sorted(found) == [
        "jobs/SWE/empty", "jobs/SWE/judged-blind", "jobs/SWE/no-jd", "jobs/SWE/orphan"
    ]
    assert "meta.yml" in found["jobs/SWE/orphan"]
    assert "Strong" in found["jobs/SWE/judged-blind"]
    assert snapshot(workspace) == before


def test_a_clean_workspace_exits_zero(tmp_path):
    workspace = tmp_path / "workspace"
    make(workspace, "fine", jd="The ad\n")

    result = run_script(workspace, SCRIPT)

    assert result.returncode == 0, result.stdout
    assert "Every folder" in result.stdout
