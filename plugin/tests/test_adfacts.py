"""Ad facts: pay, contract terms, likely duplicates and the Search rules an ad breaks,
all mirrored by the Go store."""

import json
import sys
from datetime import date
from pathlib import Path

import pytest

from conftest import run_script

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "plugin" / "scripts"
META = SCRIPTS / "meta.py"
sys.path.insert(0, str(SCRIPTS))

import adfacts  # noqa: E402
import meta  # noqa: E402

LONG_AD = "Design and run data pipelines for a large retailer. " * 10


def workspace(tmp_path, config=None):
    ws = tmp_path / "ws"
    (ws / "jobs").mkdir(parents=True)
    (ws / "workspace.json").write_text(json.dumps(config or {"tracks": ["SWE"]}))
    return ws


# ------------------------------------------------------------------------ pay


def test_annual_estimate_uses_the_unit_and_the_aud_rate():
    low, high = adfacts.annual_aud(900, 1100, "day", "AUD")
    assert (round(low), round(high)) == (207000, 253000)
    assert adfacts.pay_text(100, None, "hour", "USD") == "~A$306k/yr"
    assert adfacts.annual_aud(100, None, "hour", "XYZ") is None


@pytest.mark.parametrize(
    "low, high, unit, why",
    [(900, 1100, "hour", "looks like a day rate"),
     (120000, None, "day", "looks like an annual figure"),
     (85, 95, "year", "looks like an hourly or daily rate"),
     (85, 95, "hour", "")],
)
def test_figures_that_look_mislabelled_are_flagged(low, high, unit, why):
    assert adfacts.mislabel(low, high, unit) == why


def test_pay_fx_in_workspace_json_overrides_the_defaults(tmp_path):
    ws = workspace(tmp_path, {"pay_fx": {"USD": 2, "JPY": 0.01}})
    table = adfacts.fx_table(ws)
    assert table["USD"] == 2 and table["JPY"] == 0.01 and table["AUD"] == 1


@pytest.mark.parametrize(
    "text, want",
    [("Salary $120k - $140k + super", {"pay_min": 120000, "pay_max": 140000, "pay_unit": "year", "currency": "AUD"}),
     ("$900–$1,100 an hour", {"pay_min": 900, "pay_max": 1100, "pay_unit": "hour", "currency": "AUD"}),
     ("USD 80 per hour", {"pay_min": 80, "pay_unit": "hour", "currency": "USD"}),
     ("$750 per day", {"pay_min": 750, "pay_unit": "day", "currency": "AUD"}),
     ("Join 5 teams", {})],
)
def test_pay_is_read_as_figure_unit_and_currency(text, want):
    assert adfacts.read_pay(text) == want


# ---------------------------------------------------------------------- terms


@pytest.mark.parametrize(
    "text, want",
    [("This is a 6 month contract with possible extension.",
      {"term_months": "6", "employment_type": "contract", "extension": "possible"}),
     ("12-month fixed term role. No extension.",
      {"term_months": "12", "employment_type": "fixed-term", "extension": "no"}),
     ("Permanent full time. We are unable to offer visa sponsorship.",
      {"employment_type": "permanent", "sponsorship": "not-offered"}),
     ("Visa sponsorship available.", {"sponsorship": "offered"})],
)
def test_terms_are_read_only_as_stated(text, want):
    assert adfacts.read_terms(text) == want


# ----------------------------------------------------------------- duplicates


def test_title_key_drops_level_words_and_trailing_brackets():
    assert adfacts.title_key("Mid to Senior Level Data Engineer (Hybrid)") == \
        adfacts.title_key("Mid to Senior Data Engineer")
    assert adfacts.company_key("MSL Group Pty Ltd") == adfacts.company_key("MSL")


def test_create_refuses_a_likely_duplicate_and_names_the_folder(tmp_path):
    ws = workspace(tmp_path)
    first = meta.create(ws, {"title": "Mid to Senior Data Engineer", "company": "MSL", "track": "SWE"})
    result = run_script(ws, META, "create", "--track", "SWE", "--company", "MSL Pty Ltd",
                        "--title", "Mid to Senior Level Data Engineer")
    assert result.returncode == 1 and str(first) in result.stderr
    assert "same employer and title" in result.stderr


def test_the_same_ad_text_under_another_url_and_title_is_a_duplicate(tmp_path):
    ws = workspace(tmp_path)
    first = meta.create(ws, {"title": "Data Engineer", "company": "AGL", "track": "SWE",
                             "url": "https://jora.example/1"})
    (first / "jd.md").write_text(LONG_AD)
    ad = tmp_path / "ad.txt"
    ad.write_text("  " + LONG_AD.upper())
    result = run_script(ws, META, "find-duplicates", "--company", "Chandler Macleod",
                        "--title", "Pipeline Engineer", "--jd-file", str(ad))
    assert json.loads(result.stdout)[0]["Why"] == "same ad text"


def test_a_recruiter_ad_matches_the_client_it_names(tmp_path):
    ws = workspace(tmp_path)
    meta.create(ws, {"title": "Analyst", "company": "AGL", "recruiter": "Chandler Macleod",
                     "track": "SWE"})
    result = run_script(ws, META, "find-duplicates", "--company", "Chandler Macleod",
                        "--title", "Analyst")
    assert len(json.loads(result.stdout)) == 1


def test_allow_duplicate_saves_anyway(tmp_path):
    ws = workspace(tmp_path)
    meta.create(ws, {"title": "Analyst", "company": "AGL", "track": "SWE"})
    result = run_script(ws, META, "create", "--track", "SWE", "--company", "AGL",
                        "--title", "Analyst", "--allow-duplicate")
    assert result.returncode == 0, result.stderr


# --------------------------------------------------------------- meta keys


def test_create_writes_the_ad_facts_and_show_reads_them(tmp_path):
    ws = workspace(tmp_path)
    result = run_script(
        ws, META, "create", "--track", "SWE", "--company", "AGL", "--title", "Analyst",
        "--recruiter", "Chandler Macleod", "--employment-type", "contract", "--term-months", "6",
        "--extension", "possible", "--pay-min", "900", "--pay-max", "1100", "--pay-unit", "day",
        "--currency", "AUD", "--closes-unclear", "true", "--jd-completeness", "blurb",
        "--added-by", "sweep", "--search-query", "analyst melbourne")
    assert result.returncode == 0, result.stderr
    shown = json.loads(run_script(ws, META, "show", "--folder", result.stdout.strip()).stdout)
    assert shown["Recruiter"] == "Chandler Macleod" and shown["TermMonths"] == 6
    assert shown["PayMin"] == 900 and shown["PayUnit"] == "day" and shown["ClosesUnclear"] is True
    assert shown["JDCompleteness"] == "blurb" and shown["AddedBy"] == "sweep"


def test_create_writes_location_and_work_arrangement_and_show_reads_them(tmp_path):
    ws = workspace(tmp_path)
    result = run_script(ws, META, "create", "--track", "SWE", "--company", "AGL",
                        "--title", "Analyst", "--location", "Melbourne, VIC",
                        "--work-arrangement", "hybrid")
    assert result.returncode == 0, result.stderr
    folder = result.stdout.strip()
    text = (Path(folder) / "meta.yml").read_text()
    assert 'location: "Melbourne, VIC"\nwork_arrangement: "hybrid"\n' in text
    shown = json.loads(run_script(ws, META, "show", "--folder", folder).stdout)
    assert shown["Location"] == "Melbourne, VIC" and shown["WorkArrangement"] == "hybrid"
    # Without them the keys are not written and read as empty.
    bare = run_script(ws, META, "create", "--track", "SWE", "--company", "Beta", "--title", "Analyst")
    assert "location" not in (Path(bare.stdout.strip()) / "meta.yml").read_text()
    again = json.loads(run_script(ws, META, "show", "--folder", bare.stdout.strip()).stdout)
    assert again["Location"] == "" and again["WorkArrangement"] == ""


@pytest.mark.parametrize("flag, value", [("--term-months", "0"), ("--pay-unit", "fortnight"),
                                         ("--currency", "aud"), ("--employment-type", "gig"),
                                         ("--work-arrangement", "onsite")])
def test_create_refuses_a_bad_fact(tmp_path, flag, value):
    ws = workspace(tmp_path)
    result = run_script(ws, META, "create", "--track", "SWE", "--company", "C", "--title", "T",
                        flag, value)
    assert result.returncode == 1 and not any((ws / "jobs").rglob("meta.yml"))


def test_closes_and_closes_unclear_are_exclusive(tmp_path):
    ws = workspace(tmp_path)
    result = run_script(ws, META, "create", "--track", "SWE", "--company", "C", "--title", "T",
                        "--closes", "2026-12-01", "--closes-unclear", "true")
    assert result.returncode == 1 and "not both" in result.stderr


def test_two_employers_sharing_only_a_recruiter_are_not_duplicates(tmp_path):
    ws = workspace(tmp_path)
    meta.create(ws, {"title": "Analyst", "company": "AGL", "recruiter": "Chandler Macleod",
                     "track": "SWE"})
    result = run_script(ws, META, "find-duplicates", "--company", "Origin",
                        "--recruiter", "Chandler Macleod", "--title", "Analyst")
    assert json.loads(result.stdout) == []
    # With no company stated, the recruiter stands in for it.
    result = run_script(ws, META, "find-duplicates", "--company", "",
                        "--recruiter", "Chandler Macleod", "--title", "Analyst")
    assert len(json.loads(result.stdout)) == 1


def test_a_symlinked_jd_is_not_read_for_the_text_match(tmp_path):
    ws = workspace(tmp_path)
    first = meta.create(ws, {"title": "Data Engineer", "company": "AGL", "track": "SWE"})
    outside = tmp_path / "outside.md"
    outside.write_text(LONG_AD)
    (first / "jd.md").unlink(missing_ok=True)
    (first / "jd.md").symlink_to(outside)
    assert adfacts.likely_duplicates(meta.scan(ws), "Other", "Other", LONG_AD) == []


# ------------------------------------------------------- Search rules an ad breaks


@pytest.mark.parametrize(
    "label, low, high",
    [
        ("14d ago", 14, 14),
        ("Posted 30+ Days Ago", 30, None),
        ("1mo ago", 28, 61),
        ("2w ago", 14, 20),
        ("3 hours ago", 0, 0),
        ("Just posted", 0, 0),
        ("yesterday", 1, 1),
    ],
)
def test_age_labels_read_as_day_ranges(label, low, high):
    age = adfacts.parse_age_label(label)
    assert (age.min_days, age.max_days) == (low, high)


def test_an_unreadable_label_is_unknown_not_fresh():
    assert adfacts.parse_age_label("Featured") is None
    assert adfacts.check_age(None, adfacts.Rules(max_posting_age_days=30)) is None


def test_age_at_or_past_the_limit_is_expired_and_a_range_across_it_is_borderline():
    limit = adfacts.Rules(max_posting_age_days=30)
    assert adfacts.check_age(adfacts.parse_age_label("Posted 30+ Days Ago"), limit).certain
    borderline = adfacts.check_age(adfacts.parse_age_label("1mo ago"), limit)
    assert borderline.reason == "expired" and not borderline.certain
    assert adfacts.check_age(adfacts.parse_age_label("14d ago"), limit) is None


def test_ambiguous_age_labels_decide_the_borderline():
    discard = adfacts.rules_from({"max_posting_age_days": 30,
                                  "ambiguous_age_labels": {"1MO  ago": "discard"}})
    keep = adfacts.rules_from({"max_posting_age_days": 30,
                               "ambiguous_age_labels": {"1mo ago": "keep"}})
    age = adfacts.parse_age_label("1mo ago")
    assert adfacts.check_age(age, discard).certain
    assert adfacts.check_age(age, keep) is None


def test_a_posted_date_wins_over_the_label():
    age = adfacts.age_of("2026-11-10", "1mo ago", date(2026, 11, 16))
    assert (age.min_days, age.max_days) == (6, 6)


def test_applicant_caps_are_per_source_and_registry_rules_add_to_them():
    found = adfacts.rules_from(
        {"max_applicants": {"LinkedIn": 100}},
        [{"name": "seek", "type": "browser", "rules": {"max_applicants": 50}}],
    )
    assert found.applicant_cap("linkedin") == 100 and found.applicant_cap("seek") == 50
    hits = adfacts.evaluate(found, source="linkedin", applicants=140)
    assert [h.reason for h in hits] == ["applicant_cap"]
    assert adfacts.evaluate(found, source="greenhouse:acme", applicants=500) == []


def test_contract_length_is_advisory_only():
    found = adfacts.rules_from({"max_contract_months": 6})
    hits = adfacts.evaluate(found, text="This is a 12 month contract role.")
    assert hits[0].reason == "contract_length" and hits[0].advisory
    assert adfacts.deciding(hits) is None


def test_blockers_in_the_ad_text_are_a_rule_too():
    found = adfacts.rules_from({})
    hits = adfacts.evaluate(found, text="Applicants must hold Australian citizenship.",
                            blockers=adfacts.BLOCKERS)
    assert adfacts.deciding(hits).reason == "blocker"


@pytest.mark.parametrize(
    "bad",
    [{"max_posting_age_days": 0}, {"max_applicants": {"linkedin": -1}},
     {"ambiguous_age_labels": {"1mo ago": "maybe"}}, ["30"]],
)
def test_a_bad_rule_is_refused_with_its_key(bad):
    with pytest.raises(adfacts.RulesError):
        adfacts.rules_from(bad)
