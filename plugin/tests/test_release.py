"""The release archive carries every Plugin file an installed copy needs."""

import re
import subprocess

from conftest import ROOT

# Tracked under plugin/ but not part of an installed Plugin.
NOT_SHIPPED = ("plugin/tests/",)


def archive_patterns():
    """The ``plugin/`` globs of .goreleaser.yaml's archive ``files`` list, as regexes."""
    config = (ROOT / ".goreleaser.yaml").read_text()
    globs = re.findall(r"^\s+- (plugin/\S+)$", config, re.M)
    return [
        re.compile(
            re.escape(glob).replace(r"\*\*", ".*").replace(r"\*", "[^/]*") + "$"
        )
        for glob in globs
    ]


def test_release_archive_ships_every_plugin_file():
    tracked = subprocess.run(
        ["git", "ls-files", "plugin"], cwd=ROOT, capture_output=True, text=True, check=True
    ).stdout.splitlines()
    patterns = archive_patterns()
    missing = [
        path for path in tracked
        if not path.startswith(NOT_SHIPPED) and not any(p.match(path) for p in patterns)
    ]
    assert patterns and not missing, f".goreleaser.yaml leaves out: {missing}"
