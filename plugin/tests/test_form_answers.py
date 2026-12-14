"""form-answers.py reads profile/form-answers.yml; nothing else does."""

import importlib.util
import json
import re

import pytest

from conftest import ROOT, copy_fixture_workspace, run_script

SCRIPT = ROOT / "plugin" / "scripts" / "form-answers.py"
spec = importlib.util.spec_from_file_location("form_answers", SCRIPT)
form_answers = importlib.util.module_from_spec(spec)
spec.loader.exec_module(form_answers)


def schema_example():
    schema = (ROOT / "SCHEMA.md").read_text()
    section = schema.split("### `form-answers.yml`", 1)[1]
    return re.search(r"```yaml\n(.*?)```", section, re.S).group(1)


def write(workspace, text):
    (workspace / "profile" / "form-answers.yml").write_text(text)


def test_the_schema_example_reads_whole():
    answers, warnings = form_answers.parse(schema_example())

    assert warnings == []
    assert set(answers) == {"schema", "flexible_work", "unknown_policy", *form_answers.SECTIONS} - {
        "diversity"
    }
    assert answers["address"]["postcode"] == "4000"
    assert answers["phone"]["compact"] == "+61400000000"
    assert answers["work_rights"]["needs_sponsorship"] is True
    assert answers["declarations"] == {"default": "No", "background_check_consent": "Yes"}


def test_blank_answers_and_comments_are_unknown():
    answers, warnings = form_answers.parse(
        "# mine\n\nidentity:\n  title:\n  legal_first: Alex  # as on the passport\n"
        'address: {city: "", state: QLD}\ndiversity:\nflexible_work:\n'
    )

    assert warnings == []
    assert answers == {
        "schema": 1,
        "unknown_policy": "ask",
        "identity": {"legal_first": "Alex"},
        "address": {"state": "QLD"},
    }


def test_unknown_keys_are_warned_about_and_left_out():
    answers, warnings = form_answers.parse(
        "identity: {legal_frist: Alex}\nhobbies:\n  first: chess\nnickname: Al\n"
        "diversity: {veteran: \"No\"}\n"
    )

    assert [w.split(" ignored")[0] for w in warnings] == [
        "1: unknown key identity.legal_frist",
        "3: unknown key hobbies.first",
        "4: unknown key nickname",
    ]
    assert answers == {"schema": 1, "unknown_policy": "ask", "diversity": {"veteran": "No"}}


@pytest.mark.parametrize(
    "text, line",
    [
        ("schema: 2\n", 1),
        ("unknown_policy: guess\n", 1),
        ("consents: {privacy_statement: yes}\n", 1),
        ("work_rights:\n  needs_sponsorship: maybe\n", 2),
        ("identity: Alex\n", 1),
        ("  title: Mx\n", 1),
        ("identity:\n    title: Mx\n", 2),
        ("identity:\n  title: Mx\n  title: Dr\n", 3),
        ("phone: {display: '+61 400 000 000'}\n", 1),
        ("address:\n  street: {number: 1}\n", 2),
        ("links: {linkedin: x,\n", 1),
    ],
)
def test_a_broken_line_fails_naming_it_but_not_the_answer(tmp_path, text, line):
    workspace = copy_fixture_workspace(tmp_path)
    write(workspace, text)

    result = run_script(workspace, SCRIPT)

    assert result.returncode == 1
    assert f"form-answers.yml:{line}:" in result.stderr
    assert "400 000 000" not in result.stderr
    assert result.stdout == ""


def test_a_missing_file_answers_nothing(tmp_path):
    workspace = copy_fixture_workspace(tmp_path)

    result = run_script(workspace, SCRIPT)

    assert result.returncode == 0
    assert json.loads(result.stdout) == {"schema": 1, "unknown_policy": "ask"}
    assert "ask the Owner" in result.stderr


def test_only_form_answers_reads_the_file():
    """No other plugin script touches profile/form-answers.yml: it is the Owner's alone."""
    scripts = [
        path
        for path in (ROOT / "plugin" / "scripts").glob("*.py")
        if path.name != "form-answers.py"
    ]
    readers = [path.name for path in scripts if "form-answers" in path.read_text()]
    assert readers == []
