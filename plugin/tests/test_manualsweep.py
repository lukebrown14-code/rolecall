"""manualsweep.py records one run's manual Source outcomes as a JSON file.

The feature used to be ``sweep.py --record-manual``; the Sweep is the MCP server's
``run_sweep`` tool now, so only the manual record stays a script.
"""

import json
import sys

import pytest

from conftest import ROOT, run_script

SCRIPTS = ROOT / "plugin" / "scripts"
sys.path.insert(0, str(SCRIPTS))

import manualsweep  # noqa: E402

SCRIPT = SCRIPTS / "manualsweep.py"

REGISTRY = {"sources": [
    {"name": "Job Board", "type": "browser", "last_swept": "2000-01-01",
     "search_url": "https://example.test/jobs?where={location}"},
    {"name": "Careers", "type": "manual"},
]}


def workspace(tmp_path, config):
    (tmp_path / "jobs").mkdir(parents=True, exist_ok=True)
    (tmp_path / "workspace.json").write_text(json.dumps(config))
    return tmp_path


def write_results(tmp_path, results):
    path = tmp_path / "results.json"
    path.write_text(json.dumps(results))
    return path


def test_outcomes_are_validated_and_saved(tmp_path):
    ws = workspace(tmp_path, REGISTRY)
    input_path = write_results(tmp_path, [
        {"source": "job board", "query": "Analyst", "location": "New South Wales",
         "status": "searched", "count": 0},
        {"source": "Careers", "query": "Analyst", "status": "blocked", "note": "Login"},
    ])

    result = run_script(ws, SCRIPT, str(input_path))

    assert result.returncode == 0, result.stderr
    (log,) = (ws / "jobs" / "manual-sweeps").glob("*.json")
    run = json.loads(log.read_text())
    assert run["results"][0]["source"] == "Job Board"
    assert run["results"][0]["count"] == 0
    assert run["results"][1]["note"] == "Login"
    assert (log.stat().st_mode & 0o777) == 0o600


def test_the_array_can_come_from_stdin(tmp_path):
    ws = workspace(tmp_path, REGISTRY)
    result = run_script(ws, SCRIPT, "-", stdin=json.dumps(
        [{"source": "Job Board", "query": "Analyst", "status": "searched", "count": 2}]))
    assert result.returncode == 0, result.stderr
    (log,) = (ws / "jobs" / "manual-sweeps").glob("*.json")
    assert json.loads(log.read_text())["results"][0]["count"] == 2


def test_without_a_registry_seek_and_linkedin_are_accepted(tmp_path):
    ws = workspace(tmp_path, {"tracks": ["SWE"]})
    result = run_script(ws, SCRIPT, "-", stdin=json.dumps(
        [{"source": "LinkedIn", "query": "Analyst", "status": "searched", "count": 0}]))
    assert result.returncode == 0, result.stderr


def test_the_catalogues_free_text_sources_are_accepted(tmp_path):
    ws = workspace(tmp_path, {"sources": [{"name": "Careers", "type": "manual"}]})
    (ws / "jobs" / "roles.json").write_text(json.dumps(
        {"version": 1, "manual_search_sources": ["Seek"]}))
    result = run_script(ws, SCRIPT, "-", stdin=json.dumps(
        [{"source": "Seek", "query": "Analyst", "status": "searched", "count": 0}]))
    assert result.returncode == 0, result.stderr


@pytest.mark.parametrize(
    "results, wanted",
    [
        ([], "non-empty JSON array"),
        ([{"source": "Nope", "query": "Analyst", "status": "searched", "count": 0}],
         "unknown or disabled manual Source"),
        ([{"source": "Careers", "query": "", "status": "searched", "count": 0}],
         "query must be non-empty"),
        ([{"source": "Careers", "query": "Analyst", "status": "searched"}],
         "non-negative count"),
        ([{"source": "Careers", "query": "Analyst", "status": "blocked", "count": 1}],
         "need a note and no count"),
        ([{"source": "Careers", "query": "Analyst", "status": "maybe"}],
         "status must be searched, blocked or skipped"),
    ],
)
def test_a_bad_run_is_refused_with_a_message(tmp_path, results, wanted):
    ws = workspace(tmp_path, REGISTRY)
    input_path = write_results(tmp_path, results)

    result = run_script(ws, SCRIPT, str(input_path))

    assert result.returncode == 1 and wanted in result.stderr
    assert not (ws / "jobs" / "manual-sweeps").exists()


def test_a_disabled_source_cannot_be_recorded(tmp_path):
    ws = workspace(tmp_path, {"sources": [{"name": "Careers", "type": "manual", "enabled": False}]})
    input_path = write_results(tmp_path, [
        {"source": "Careers", "query": "Analyst", "status": "searched", "count": 0}])
    result = run_script(ws, SCRIPT, str(input_path))
    assert result.returncode == 1 and "unknown or disabled manual Source" in result.stderr


def test_manual_entries_reads_the_registry(tmp_path):
    ws = workspace(tmp_path, REGISTRY)
    assert [entry["name"] for entry in manualsweep.manual_entries(ws)] == ["Job Board", "Careers"]
