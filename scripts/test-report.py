#!/usr/bin/env python3
"""Summarise `go test -json` output: counts, failures and every skipped test.

    go test -json ./... > test.json || status=$?
    python3 scripts/test-report.py test.json [--fail-on-skip]

A test that starts skipping (a missing tool, a changed environment) looks like a pass in
`go test` output. This lists each skip with its reason so a reviewer can see it. By default
skips never fail the run; --fail-on-skip is for a job whose tools are installed on purpose,
where any skip means the tools did not run. The summary is also appended to
$GITHUB_STEP_SUMMARY when that is set. Failed tests' output is printed so the plain log
still explains a failure. The exit status is 1 only for --fail-on-skip with a skip.
"""
import argparse
import json
import os
import re
import sys

REASON = re.compile(r"\.go:\d+: (.*)")


def read_events(paths):
    for path in paths:
        with open(path, encoding="utf-8", errors="replace") as handle:
            for line in handle:
                line = line.strip()
                if not line:
                    continue
                try:
                    yield json.loads(line)
                except json.JSONDecodeError:
                    # Build output that is not a test event: keep it visible.
                    print(line)


def summarise(events):
    """Return counts, skipped (package, test, reason) and the output of failures."""
    output = {}
    counts = {"pass": 0, "fail": 0, "skip": 0}
    skipped = []
    failed = []
    failed_packages = set()
    for event in events:
        package, test, action = event.get("Package", ""), event.get("Test"), event["Action"]
        key = (package, test)
        if action == "output":
            output.setdefault(key, []).append(event.get("Output", ""))
        elif test and action in counts:
            counts[action] += 1
            if action == "skip":
                reasons = [
                    match.group(1)
                    for text in output.get(key, [])
                    for match in [REASON.search(text)]
                    if match
                ]
                skipped.append((package, test, reasons[-1].strip() if reasons else ""))
            elif action == "fail":
                failed.append(key)
        elif not test and action == "fail":
            failed_packages.add(package)
    # A package that failed with no failing test (a build error, a panic) has its own output.
    named = {package for package, _ in failed}
    for package in sorted(failed_packages - named):
        failed.append((package, None))
    return counts, skipped, failed, output


def render(counts, skipped, failed):
    lines = [
        "### Go tests",
        "",
        f"{counts['pass']} passed, {counts['skip']} skipped, {counts['fail']} failed.",
    ]
    if skipped:
        lines += ["", f"#### Skipped tests ({len(skipped)})", ""]
        for package, test, reason in sorted(skipped):
            short = package.split("/rolecall/")[-1]
            lines.append(f"- `{short}` {test}" + (f": {reason}" if reason else ""))
    else:
        lines += ["", "No tests skipped."]
    if failed:
        lines += ["", f"#### Failed ({len(failed)})", ""]
        lines += [f"- `{package.split('/rolecall/')[-1]}` {test or '(package)'}" for package, test in failed]
    return "\n".join(lines) + "\n"


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("files", nargs="+", help="go test -json output files")
    parser.add_argument("--fail-on-skip", action="store_true", help="exit 1 if any test skipped")
    args = parser.parse_args(argv)

    counts, skipped, failed, output = summarise(read_events(args.files))
    for key in failed:
        print(f"::group::output of failed {key[1] or 'package'} ({key[0]})")
        sys.stdout.write("".join(output.get(key, [])))
        print("::endgroup::")
    report = render(counts, skipped, failed)
    print(report)
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as handle:
            handle.write(report)
    if args.fail_on_skip and skipped:
        print(f"{len(skipped)} test(s) skipped; this job installs its tools, so none may skip.")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
