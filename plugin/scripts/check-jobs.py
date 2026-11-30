#!/usr/bin/env python3
"""List the Application folders a capture or Sweep left broken.

    python3 plugin/scripts/check-jobs.py --data <workspace> [--json]

Reports, for ``jobs/<track>/<folder>``:

- a folder with no meta.yml, which no reader treats as an Application;
- an Application whose jd.md is empty or missing;
- an Application whose ``fit`` is set although jd.md is empty, so the verdict
  never saw the ad.

Exit 0 when there is nothing to report, 1 otherwise. Read-only: it writes nothing.
"""

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import meta as meta_store  # noqa: E402
from workspace import add_data_argument, workspace_from_cli  # noqa: E402

# Folders directly under jobs/ that are not Tracks (SCHEMA.md).
NOT_TRACKS = ("_archive", "manual-sweeps")


def _has_ad(folder):
    jd = folder / "jd.md"
    return jd.is_file() and bool(jd.read_text(errors="replace").strip())


def check(workspace):
    """Every finding as ``{"folder", "problem"}``, sorted by folder."""
    jobs = Path(workspace) / "jobs"
    found = []
    for track in sorted(jobs.iterdir()) if jobs.is_dir() else []:
        if not track.is_dir() or track.name in NOT_TRACKS or track.name.startswith("."):
            continue
        for folder in sorted(track.iterdir()):
            if not folder.is_dir() or folder.name.startswith("."):
                continue
            app = meta_store.rescan(folder)
            if app is None:
                problem = "no meta.yml, so it is not an Application"
            elif _has_ad(folder):
                continue
            elif app.fit:
                problem = f"jd.md is empty but fit is {app.fit}: the verdict never saw the ad"
            else:
                problem = "jd.md is empty"
            found.append({"folder": folder.relative_to(workspace).as_posix(), "problem": problem})
    return found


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
            print(f"{len(found)} folder(s) need attention.")
        else:
            print("Every folder is an Application with its ad.")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
