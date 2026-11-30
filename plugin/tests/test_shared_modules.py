"""The shared plugin modules: one Workspace loader, one signal vocabulary, one writer."""

import json
import re
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "plugin" / "scripts"))

import signals  # noqa: E402
import workspace  # noqa: E402
import workspaceio  # noqa: E402


def test_workspace_load_reads_the_shared_fields(tmp_path):
    (tmp_path / "workspace.json").write_text(
        json.dumps(
            {
                "tracks": ["SWE", "Platform"],
                "search_area": {"places": ["Australia"], "remote": "in-places"},
                "letterWordCap": 300,
                "blockers": ["x"],
                "sources": {"greenhouse": ["a"]},
            }
        )
    )
    cfg = workspace.load(tmp_path)
    assert cfg.tracks == ["SWE", "Platform"]
    assert cfg.search_area == {"places": ["Australia"], "remote": "in-places"}
    assert cfg.gates == {"letterWordCap": 300}
    assert cfg.blockers == ["x"]
    assert cfg.sources == {"greenhouse": ["a"]}


def test_workspace_load_defaults_on_missing_or_broken_file(tmp_path):
    assert workspace.load(tmp_path).tracks == []
    (tmp_path / "workspace.json").write_text("{not json")
    cfg = workspace.load(tmp_path)
    assert cfg.tracks == [] and cfg.gates == {} and cfg.sources == {}


def test_signals_own_blockers_add_to_the_defaults():
    assert signals.blockers_for(None) == signals.BLOCKERS
    custom = signals.blockers_for([("secret handshake", "custom")])
    assert custom[: len(signals.BLOCKERS)] == signals.BLOCKERS
    assert signals.blocker_hits("Nothing of the sort here.", custom) == []
    assert signals.blocker_hits("A secret handshake is required.", custom) == ["custom"]


@pytest.mark.parametrize(
    "ad, hit",
    [
        ("We build in .NET and C#.", [".NET", "C#"]),
        ("We love the internet and C## style.", []),
        ("No .NET experience is required.", []),
    ],
)
def test_a_plain_text_blocker_matches_whole_words(ad, hit):
    blockers = signals.blockers_for([".NET", "C#"])
    assert signals.blocker_hits(ad, blockers) == hit
    citizen = "You must be an Australian citizen."
    assert signals.blocker_hits(citizen, blockers) == ["requires Australian citizenship"]


def test_a_default_blocker_is_dropped_by_name_or_replaced_by_label():
    citizen = "You must be an Australian citizen."
    dropped = signals.blockers_for([], ["citizenship"])
    assert signals.blocker_hits(citizen, dropped) == []
    assert len(dropped) == len(signals.BLOCKERS) - 1
    replaced = signals.blockers_for([["citizens only", "requires Australian citizenship"]])
    assert len(replaced) == len(signals.BLOCKERS)
    assert signals.blocker_hits(citizen, replaced) == []
    assert len(signals.DEFAULT_BLOCKER_NAMES) == len(signals.DEFAULT_BLOCKERS)


@pytest.mark.parametrize(
    "configured, dropped, wanted",
    [
        ([3], [], "blockers[0]"),
        ([" "], [], "blockers[0]"),
        (["fine", ["one"]], [], "blockers[1]"),
        ([["(", "broken"]], [], "not a regular expression"),
        ([], ["citizen"], "drop_default_blockers"),
        ([], "citizenship", "drop_default_blockers"),
    ],
)
def test_a_blocker_of_the_wrong_shape_is_named(configured, dropped, wanted):
    with pytest.raises(ValueError, match=re.escape(wanted)):
        signals.blockers_for(configured, dropped)


def test_atomic_write_publishes_bytes_with_the_mode(tmp_path):
    path = tmp_path / "out" / "f.txt"
    path.parent.mkdir()
    workspaceio.atomic_write(path, b"hello", 0o600)
    assert path.read_bytes() == b"hello"
    assert (path.stat().st_mode & 0o777) == 0o600
