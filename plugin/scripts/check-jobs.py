#!/usr/bin/env python3
"""List the Application folders a capture or Sweep left broken.

    python3 plugin/scripts/check-jobs.py --data <workspace> [--json]

Reports, for ``jobs/<track>/<folder>``:

- a folder with no meta.yml, which no reader treats as an Application;
- an Application whose jd.md is empty or missing;
- an Application whose ``fit`` is set although jd.md is empty, so the verdict
  never saw the ad;
- Applications saved with the same ad URL, and a ``url`` that is a page of
  search results.

Dismissed Applications are left alone.

Exit 0 when there is nothing to report, 1 otherwise. Read-only: it writes nothing.
"""

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import adfacts  # noqa: E402
import meta as meta_store  # noqa: E402
from workspace import add_data_argument, workspace_from_cli  # noqa: E402

# Folders directly under jobs/ that are not Tracks (SCHEMA.md).
NOT_TRACKS = ("_archive", "manual-sweeps")


def _has_ad(folder):
    jd = folder / "jd.md"
    return jd.is_file() and bool(jd.read_text(errors="replace").strip())


def check(workspace):
    """Every finding as ``{"folder", "problem"}``, sorted by folder."""
    workspace = Path(workspace)
    jobs = workspace / "jobs"
    found = []
    addresses = {}  # url_key -> the folders saved with it
    for track in sorted(jobs.iterdir()) if jobs.is_dir() else []:
        if not track.is_dir() or track.name in NOT_TRACKS or track.name.startswith("."):
            continue
        for folder in sorted(track.iterdir()):
            if not folder.is_dir() or folder.name.startswith("."):
                continue
            name = folder.relative_to(workspace).as_posix()
            app = meta_store.rescan(folder)
            if app is None:
                found.append((name, "no meta.yml, so it is not an Application"))
                continue
            if app.status == "Dismissed":
                continue
            if not _has_ad(folder):
                found.append((name, "jd.md is empty" if not app.fit else
                              f"jd.md is empty but fit is {app.fit}: the verdict never saw the ad"))
            if adfacts.is_search_url(app.url):
                found.append((name, "url is a page of search results, not the ad"))
            elif adfacts.url_key(app.url):
                addresses.setdefault(adfacts.url_key(app.url), []).append(name)
    for names in addresses.values():
        for name in names[1:]:
            found.append((name, f"same ad URL as {names[0]}"))
    return [{"folder": folder, "problem": problem} for folder, problem in sorted(found)]


def main(argv=None):
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    add_data_argument(parser)
    parser.add_argument("--json", action="store_true", help="machine-readable output")
    args = parser.parse_args(argv)
    workspace = Path(workspace_from_cli(args.data))
    found = check(workspace)
    if args.json:
        print(json.dumps(found, indent=2))
    else:
        for entry in found:
            print(f"{entry['folder']}\n  {entry['problem']}")
        if found:
            print(f"{len({e['folder'] for e in found})} folder(s) need attention.")
        else:
            print("Every folder is an Application with its ad and its own URL.")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
