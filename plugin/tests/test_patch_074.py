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
import searcharea  # noqa: E402
import sourceregistry  # noqa: E402

META = SCRIPTS / "meta.py"
NEW_JOB = SCRIPTS / "new-job.py"
SWEEP = SCRIPTS / "sweep.py"
CHECK = SCRIPTS / "check-jobs.py"
AD = "We want an engineer to look after our services. " * 20


def configure(workspace, **keys):
    path = workspace / "workspace.json"
    settings = json.loads(path.read_text())
    settings.update(keys)
    path.write_text(json.dumps(settings))


def create(workspace, *args, title="Beacon Engineer", company="Example Beacon"):
    return run_script(
        workspace, META, "create", "--track", "SWE", "--title", title, "--company", company, *args
    )


def tree(workspace):
    return sorted(p.relative_to(workspace).as_posix() for p in workspace.rglob("*"))


# --- #288 blockers


@pytest.mark.parametrize("script, args", [(SWEEP, ()), (SCRIPTS / "rules.py", ("check",))])
def test_a_broken_blocker_stops_the_script_with_a_message(tmp_path, script, args):
    workspace = copy_fixture_workspace(tmp_path)
    configure(workspace, blockers=[42], sources=[])

    result = run_script(workspace, script, *args)

    assert result.returncode == 1
    assert "blockers[0]" in result.stderr and "Traceback" not in result.stderr


def test_a_broken_blocker_stops_capture_before_anything_is_written(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    configure(workspace, blockers=[42])
    before = tree(workspace)

    result = run_script(workspace, NEW_JOB, "--track", "SWE", "--paste", stdin=AD)

    assert result.returncode == 1 and "blockers[0]" in result.stderr
    assert tree(workspace) == before


def test_capture_reports_a_plain_text_blocker_beside_the_defaults(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    configure(workspace, blockers=["COBOL"])

    result = run_script(
        workspace, NEW_JOB, "--track", "SWE", "--paste",
        stdin=AD + "You write COBOL. You must be an Australian citizen.",
    )

    assert result.returncode == 0, result.stderr
    assert "[BLOCKER] COBOL" in result.stdout
    assert "[BLOCKER] requires Australian citizenship" in result.stdout


# --- #281, #289 and doctor's settings check


@pytest.mark.parametrize("key", ["last_swept", "search_url", "access", "enabled", "rules", "url"])
def test_a_null_source_field_is_unset(key):
    entry = {"name": "jora", "type": "manual", key: None}

    assert sourceregistry.validate_registry([entry], {})[0]["name"] == "jora"


def test_unknown_fields_make_one_line_and_role_ids_is_known():
    entries = [{"name": f"S{i}", "type": "manual", "colour": 1} for i in range(5)]
    entries.append({"name": "Boards", "type": "manual", "role_ids": ["implementation"]})

    warnings = sourceregistry.unknown_fields(entries)

    assert len(warnings) == 1
    assert "colour (S0, S1, S2 and 2 more)" in warnings[0] and "Boards" not in warnings[0]


def test_check_config_passes_the_fixture_and_fetches_nothing(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    before = tree(workspace)

    result = run_script(workspace, SWEEP, "--check-config")

    assert (result.returncode, result.stdout) == (0, ""), result.stderr
    assert tree(workspace) == before


@pytest.mark.parametrize(
    "settings, wanted",
    [
        ({"sources": [{"name": "x", "type": "manual", "last_swept": "soon"}]}, "last_swept"),
        ({"search_rules": {"max_posting_age_days": "thirty"}}, "max_posting_age_days"),
        ({"blockers": [42]}, "blockers[0]"),
    ],
)
def test_check_config_names_what_the_scripts_refuse(tmp_path, settings, wanted):
    workspace = copy_fixture_workspace(tmp_path)
    configure(workspace, **settings)

    result = run_script(workspace, SWEEP, "--check-config")

    assert result.returncode == 1 and wanted in result.stdout


# --- #287 the posted date of a fetched ad


def test_a_saved_page_supplies_its_posted_date_to_the_age_rule(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    posting = {
        "@type": "JobPosting", "title": "Old Developer", "datePosted": "2020-01-15T09:00:00Z",
        "hiringOrganization": {"name": "Example Archive"}, "description": AD,
    }
    page = tmp_path / "ad.html"
    page.write_text(
        '<html><head><script type="application/ld+json">'
        f"{json.dumps(posting)}</script></head><body>{AD}</body></html>"
    )

    result = run_script(workspace, NEW_JOB, "--track", "SWE", "--file", str(page))

    assert result.returncode == 0, result.stderr
    assert "posted           2020-01-15" in result.stdout
    assert "Search rule: expired" in result.stdout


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


@pytest.mark.parametrize("script", ["create", "new-job"])
def test_a_search_page_url_is_saved_with_a_warning(tmp_path, script):
    workspace = copy_fixture_workspace(tmp_path)
    url = "https://careers.example.test/search/?q=software&locationsearch=sydney"

    if script == "create":
        result = create(workspace, "--url", url)
    else:
        result = run_script(
            workspace, NEW_JOB, "--track", "SWE", "--paste", "--source", url, stdin=AD
        )

    assert result.returncode == 0, result.stderr
    assert adfacts.SEARCH_URL_WARNING in result.stdout + result.stderr


# --- #284 and the folder check


def test_create_without_the_ad_warns_and_still_prints_only_the_folder(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)

    result = create(workspace)

    assert result.returncode == 0
    assert "empty jd.md" in result.stderr
    assert Path(result.stdout.strip()).is_dir() and result.stdout.count("\n") == 1


def test_the_folder_check_names_shared_and_search_urls_but_skips_dismissed(tmp_path):
    workspace = tmp_path / "workspace"
    for name, url, status in (
        ("a", "https://jobs.example.test/1", "Lead"),
        ("b", "https://jobs.example.test/1?utm_source=x", "Applied"),
        ("c", "https://jobs.example.test/1", "Dismissed"),
        ("d", "https://jobs.example.test/search?q=dev", "Lead"),
    ):
        folder = workspace / "jobs" / "SWE" / name
        folder.mkdir(parents=True)
        (folder / "jd.md").write_text("The ad\n")
        (folder / "meta.yml").write_text(
            f"schema: 1\ntitle: T\ncompany: C\ntrack: SWE\nurl: {url}\n"
            f"status_log:\n  - {{status: {status}, at: 2026-01-01}}\n"
        )

    result = run_script(workspace, CHECK, "--json")

    assert [(e["folder"], e["problem"]) for e in json.loads(result.stdout)] == [
        ("jobs/SWE/b", "same ad URL as jobs/SWE/a"),
        ("jobs/SWE/d", "url is a page of search results, not the ad"),
    ]


# --- #282 locations


AUSTRALIA = {"places": ["Australia"], "remote": "in-places"}


@pytest.mark.parametrize(
    "location, keep, recognised",
    [
        ("San Jose, CR", False, True),
        ("Remote - Colombia", False, True),
        ("Vietnam (Remote)", False, True),
        ("Remote, AT", False, True),
        ("Melbourne, AU", True, True),
        ("Perth, WA", True, True),
        ("Remote", True, True),
        ("Atlantis", True, False),
        ("", True, False),
        ("San Jose, CA", True, False),
    ],
)
def test_locations_are_judged_and_unknown_ones_noticed(location, keep, recognised):
    assert searcharea.judge_location(location, AUSTRALIA) == (keep, recognised)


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


# --- #292, #293 the report and file modes


def test_the_sweep_report_is_private_and_names_the_command_that_made_it(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)
    configure(workspace, sources=[{"name": "Jora", "type": "manual"}])

    result = run_script(workspace, SWEEP, "--track", "SWE")

    assert result.returncode == 0, result.stderr
    report = workspace / "jobs" / "sweep-candidates.md"
    assert report.stat().st_mode & 0o777 == 0o600
    assert f"python3 {SWEEP}" in report.read_text() and "--track SWE" in report.read_text()
    assert "`plugin/scripts/sweep.py`" not in report.read_text()
