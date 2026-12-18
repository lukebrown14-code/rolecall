"""The 0.7.4 fixes, driven through the scripts as the Owner and the skills run them."""

import json
import re
import sys
from pathlib import Path

import pytest

from conftest import ROOT, copy_fixture_workspace, run_script

SCRIPTS = ROOT / "plugin" / "scripts"
sys.path.insert(0, str(SCRIPTS))
import adfacts  # noqa: E402

META = SCRIPTS / "meta.py"
AD = "We want an engineer to look after our services. " * 20


def create(workspace, *args, title="Beacon Engineer", company="Example Beacon"):
    return run_script(
        workspace, META, "create", "--track", "SWE", "--title", title, "--company", company, *args
    )


def tree(workspace):
    return sorted(p.relative_to(workspace).as_posix() for p in workspace.rglob("*"))


# --- #286, #285 URLs


def test_the_same_ad_url_is_a_duplicate_whatever_the_title(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    first = create(workspace, "--url", "https://www.jobs.example.test/ad/9/?utm_source=a")
    before = tree(workspace)

    again = create(
        workspace, "--url", "http://jobs.example.test/ad/9", title="Renamed", company="Other"
    )

    assert first.returncode == 0, first.stderr
    assert again.returncode == 1 and "same ad URL" in again.stderr
    assert tree(workspace) == before


@pytest.mark.parametrize(
    "first, second",
    [
        ("https://jobs.example.test/view?gh_jid=1", "https://jobs.example.test/view?gh_jid=2"),
        ("https://jobs.example.test/search/?q=dev", "https://jobs.example.test/search/?q=dev"),
    ],
)
def test_different_ads_and_search_pages_are_not_url_duplicates(tmp_path, first, second):
    workspace = copy_fixture_workspace(tmp_path)
    assert create(workspace, "--url", first).returncode == 0

    result = create(workspace, "--url", second, title="Another Role", company="Other")

    assert result.returncode == 0, result.stderr


def test_a_search_page_url_is_saved_with_a_warning(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    url = "https://careers.example.test/search/?q=software&locationsearch=sydney"

    result = create(workspace, "--url", url)

    assert result.returncode == 0, result.stderr
    assert adfacts.SEARCH_URL_WARNING in result.stdout + result.stderr


# --- #284


def test_create_without_the_ad_warns_and_still_prints_only_the_folder(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)

    result = create(workspace)

    assert result.returncode == 0
    assert "empty jd.md" in result.stderr
    assert Path(result.stdout.strip()).is_dir() and result.stdout.count("\n") == 1


# --- #282 locations


def test_no_gazetteer_code_is_also_a_state_or_province():
    states = set(
        "AL AK AZ AR CA CO CT DE FL GA HI ID IL IN IA KS KY LA ME MD MA MI MN MS MO MT NE NV NH "
        "NJ NM NY NC ND OH OK OR PA RI SC SD TN TX UT VT VA WA WV WI WY DC PR "
        "AB BC MB NB NL NS NT NU ON PE QC SK YT SA SE SP".split()
    )
    gazetteer = json.loads((ROOT / "plugin" / "gazetteer.json").read_text())
    codes = [c["code"] for c in gazetteer["countries"].values() if "code" in c]

    assert codes and len(codes) == len(set(codes)) and not states & set(codes)
    assert all(re.fullmatch("[A-Z]{2}", code) for code in codes)
    for members in gazetteer["groups"].values():
        assert set(members) <= set(gazetteer["countries"])
