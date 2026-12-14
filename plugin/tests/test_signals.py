"""signals.scan finds the visa, clearance and contract wording that decides a role."""

import sys

import pytest

from conftest import ROOT

sys.path.insert(0, str(ROOT / "plugin" / "scripts"))

import signals  # noqa: E402


def labels(text, kind="BLOCKER"):
    return [label for label, signal in signals.scan(text) if signal == kind]


@pytest.mark.parametrize(
    "text,expected",
    [
        ("Applicants must be Australian citizens.", "requires Australian citizenship"),
        ("You must hold an NV1 clearance.", "requires an AU security clearance (citizens only)"),
        ("Baseline clearance is required for this role.", "requires an AU security clearance (citizens only)"),
        ("Must be an Australian permanent resident.", "asks for permanent residency"),
        ("Candidates must be PR holders.", "asks for permanent residency"),
        ("Australian citizen or PR required.", "requires Australian citizenship"),
        ("We are unable to provide visa sponsorship for this role.", "states sponsorship is not available"),
        ("No sponsorship available.", "states sponsorship is not available"),
        (
            "Unrestricted working rights are essential.",
            "asks for unrestricted work rights (short-contract visas have a term limit)",
        ),
    ],
)
def test_real_blockers_detected(text, expected):
    assert expected in labels(text)


@pytest.mark.parametrize(
    "text",
    [
        "You will do PR review and mentor others on code review.",
        "Open a PR, get a review, merge. We love small PRs.",
        "Reviewing pr comments daily.",
        "We encourage applications from Aboriginal and Torres Strait Islander people, Australian citizens and permanent residents.",
        "We are an equal opportunity employer and welcome Australian citizens, residents and visa holders alike.",
        "Australian citizenship is not required.",
        "Citizenship is not a requirement for this role.",
        "You do not need to be an Australian citizen.",
        "No security clearance required.",
        "Permanent residency is not necessary; we support working-holiday visa holders.",
    ],
)
def test_false_positives_not_flagged(text):
    assert labels(text) == []


def test_negation_does_not_hide_a_real_blocker_in_another_sentence():
    text = "Citizenship is not required for the graduate stream. This role requires NV1 clearance."
    assert any("clearance" in label for label in labels(text))


def test_sponsorship_refusal_not_cancelled_by_negation_logic():
    assert labels("We do not offer sponsorship.") == ["states sponsorship is not available"]


def test_favourable_short_contract():
    assert "short contract term — suits a short-contract visa" in labels(
        "This is a 6 month contract.", "in your favour"
    )
    assert labels("12 month contract with extension.", "in your favour") == [
        "contract role — the contract-term limit is a non-issue"
    ]


def test_blockers_interface_for_sweep():
    assert signals.BLOCKERS and all(hasattr(pattern, "search") for pattern, _ in signals.BLOCKERS)
    assert signals.FAVOURABLE
