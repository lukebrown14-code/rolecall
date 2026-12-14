#!/usr/bin/env python3
"""Record manual Source outcomes without rewriting Workspace settings.

    python3 plugin/scripts/manualsweep.py --data <workspace> results.json
    python3 plugin/scripts/manualsweep.py --data <workspace> -   # read the array from stdin

The input is the JSON array the find-jobs skill builds once its hand searches are done:
one object per query, with ``source``, ``query``, ``location`` and ``status``, plus
``count`` for a search that ran or ``note`` for one that was blocked or skipped. The whole
run is written as one file under ``jobs/manual-sweeps/``.

``sweep.py --record-manual`` used to do this; the Sweep itself is now the MCP server's
``run_sweep`` tool, so only this one feature stays a script until it has a Go home.
"""

import argparse
import json
import sys
from datetime import datetime
from pathlib import Path
from uuid import uuid4

from workspace import add_data_argument, data_from_argv, load, workspace_from_cli
from workspaceio import atomic_write


def manual_entries(workspace):
    """The Sources a Sweep cannot fetch, as ``record`` checks a result's ``source`` against
    them: the registry's browser and manual entries, then the catalogue's older free-text
    ones; with neither, Seek and LinkedIn, which refuse any fetch."""
    entries = [{"name": entry["name"], "enabled": entry["enabled"]}
               for entry in load(workspace).source_registry if entry["type"] != "api"]
    entries += [{"name": text.strip(), "enabled": True} for text in _catalogue_manual(workspace)]
    if not entries:
        entries = [{"name": name, "enabled": True} for name in ("Seek", "LinkedIn")]
    return entries


def _catalogue_manual(workspace):
    """``manual_search_sources`` of jobs/roles.json, the older free-text form."""
    try:
        catalogue = json.loads((Path(workspace) / "jobs" / "roles.json").read_text())
    except (OSError, ValueError):
        return []
    listed = catalogue.get("manual_search_sources") if isinstance(catalogue, dict) else None
    return [text for text in listed or [] if isinstance(text, str) and text.strip()]


def record(workspace, entries, results):
    """Validate a run's outcomes and write one JSON file for the whole run."""
    names = {entry["name"].lower(): entry["name"] for entry in entries if entry["enabled"]}
    if not isinstance(results, list) or not results:
        raise ValueError("manual results must be a non-empty JSON array")
    checked = []
    for result in results:
        if not isinstance(result, dict):
            raise ValueError("each manual result must be an object")
        source = result.get("source")
        if not isinstance(source, str) or source.lower() not in names:
            raise ValueError(f"unknown or disabled manual Source: {source!r}")
        query = result.get("query")
        location = result.get("location", "")
        status = result.get("status")
        count = result.get("count")
        note = result.get("note", "")
        if not isinstance(query, str) or not query.strip():
            raise ValueError(f"{source}: query must be non-empty")
        if not isinstance(location, str) or not isinstance(note, str):
            raise ValueError(f"{source}: location and note must be strings")
        if status == "searched":
            if type(count) is not int or count < 0:
                raise ValueError(f"{source}: searched results need a non-negative count")
        elif status in ("blocked", "skipped"):
            if count is not None or not note.strip():
                raise ValueError(f"{source}: {status} results need a note and no count")
        else:
            raise ValueError(f"{source}: status must be searched, blocked or skipped")
        checked.append({"source": names[source.lower()], "query": query.strip(),
                        "location": location.strip(), "status": status, "count": count,
                        "note": note.strip()})

    now = datetime.now().astimezone()
    run = {"recorded_at": now.isoformat(), "date": now.date().isoformat(), "results": checked}
    directory = Path(workspace) / "jobs" / "manual-sweeps"
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    path = directory / f"{run['date']}-{uuid4().hex}.json"
    atomic_write(path, (json.dumps(run, ensure_ascii=False, indent=2) + "\n").encode(), 0o600)
    return path


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("file", help="a JSON array of outcomes, or - for stdin")
    add_data_argument(parser)
    args = parser.parse_args(argv)
    workspace = workspace_from_cli(data_from_argv(argv))
    try:
        data = sys.stdin.read() if args.file == "-" else Path(args.file).read_text()
        path = record(workspace, manual_entries(workspace), json.loads(data))
    except (OSError, ValueError) as error:
        parser.exit(1, f"Could not record manual sweep: {error}\n")
    print(path)


if __name__ == "__main__":
    main()
