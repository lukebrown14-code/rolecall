"""``meta.py create`` saves the ad with the folder, and a refusal writes nothing."""

import json
import sys
from pathlib import Path

import pytest

from conftest import ROOT, copy_fixture_workspace, run_script

META = ROOT / "plugin" / "scripts" / "meta.py"
sys.path.insert(0, str(META.parent))
import metawrite  # noqa: E402

AD = "We want an engineer to look after our services. " * 20
ROLE = ("--track", "SWE", "--title", "Lighthouse Engineer", "--company", "Example Beacon")


def tree(workspace):
    return sorted(p.relative_to(workspace).as_posix() for p in workspace.rglob("*"))


def create(workspace, *args):
    return run_script(workspace, META, "create", *ROLE, *args)


def ad_file(tmp_path, text=AD):
    path = tmp_path / "ad.md"
    path.write_text(text)
    return str(path)


def shown(workspace, folder):
    result = run_script(workspace, META, "show", "--folder", str(folder))
    assert result.returncode == 0, result.stderr
    return json.loads(result.stdout)


def test_the_ad_lands_in_the_printed_folder_even_when_the_slug_is_taken(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)

    first = create(workspace, "--jd-file", ad_file(tmp_path))
    second = create(workspace, "--jd-file", ad_file(tmp_path, "Another ad.\n"), "--allow-duplicate")

    assert first.returncode == 0, first.stderr
    assert second.returncode == 0, second.stderr
    one, two = Path(first.stdout.strip()), Path(second.stdout.strip())
    assert two.name == one.name + "-2"
    assert (one / "jd.md").read_text() == AD.strip() + "\n"
    assert (two / "jd.md").read_text() == "Another ad.\n"
    assert (two / "jd.md").stat().st_mode & 0o777 == 0o600


@pytest.mark.parametrize("length, completeness", [(100, "blurb"), (900, "")])
def test_completeness_follows_the_text_written(tmp_path, length, completeness):
    workspace = copy_fixture_workspace(tmp_path)

    result = create(workspace, "--jd-file", ad_file(tmp_path, "a" * length))

    assert result.returncode == 0, result.stderr
    assert shown(workspace, result.stdout.strip())["JDCompleteness"] == completeness


@pytest.mark.parametrize(
    "args, wanted",
    [
        (("--employment-type", "fixed_term"), "casual, contract, fixed-term"),
        (("--sponsorship", "maybe"), "not-offered, offered, unknown"),
        (("--fit", "Great"), "Good, Marginal, Poor, Strong"),
        (("--closes", "soon"), "2026-01-31"),
        (("--posted", "soon"), "YYYY-MM-DD"),
        (("--applicants", "many"), "whole number"),
        (("--jd-completeness", "full"), "--jd-file"),
        (("--jd-completeness", "summary"), "--jd-file"),
        (("--jd-file", "/nonexistent/ad.md"), "ad.md"),
    ],
)
def test_a_refused_create_writes_nothing_and_says_what_to_fix(tmp_path, args, wanted):
    workspace = copy_fixture_workspace(tmp_path)
    before = tree(workspace)

    result = create(workspace, *args)

    assert result.returncode == 1
    assert wanted in result.stderr
    assert tree(workspace) == before


def test_an_empty_ad_file_is_refused(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    before = tree(workspace)

    result = create(workspace, "--jd-file", ad_file(tmp_path, " \n"))

    assert result.returncode == 1 and "empty" in result.stderr
    assert tree(workspace) == before


def test_a_duplicate_is_refused_naming_its_folder_and_writes_nothing(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    saved = create(workspace, "--jd-file", ad_file(tmp_path)).stdout.strip()
    before = tree(workspace)

    result = create(workspace)

    assert result.returncode == 1
    assert saved in result.stderr
    assert tree(workspace) == before


def test_a_failed_ad_write_leaves_no_folder(tmp_path, monkeypatch):
    workspace = copy_fixture_workspace(tmp_path)
    before = tree(workspace)
    write = metawrite.atomic_write

    def fail_on_jd(path, data, mode):
        if Path(path).name == "jd.md":
            raise OSError("no space left for jd.md")
        write(path, data, mode)

    monkeypatch.setattr(metawrite, "atomic_write", fail_on_jd)
    fields = {"title": "Lighthouse Engineer", "company": "Example Beacon", "track": "SWE"}

    with pytest.raises(OSError, match="jd.md"):
        metawrite.create(workspace, fields, jd_text=AD)

    assert tree(workspace) == before
