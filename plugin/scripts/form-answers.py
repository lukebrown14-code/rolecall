#!/usr/bin/env python3
"""Print the Owner's structured form answers as JSON.

    python3 plugin/scripts/form-answers.py --data <workspace>

Reads ``profile/form-answers.yml`` (SCHEMA.md): the answers application forms ask for
again and again. No YAML library: a top-level ``key: value``, or a section given as a
one-line flow map or as ``key: value`` lines indented two spaces below it.

An answer that is not in the output is unknown: ask the Owner, never guess. A missing
file prints only ``schema`` and ``unknown_policy``. A key nothing reads is warned about
on stderr and left out. Exit 1 when the file cannot be read. Read-only.

A message names the file, line and key, never an answer: they are personal data.
"""

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from metayaml import KEY, MetaError, blank, flow_map, scalar  # noqa: E402
from workspace import add_data_argument, workspace_from_cli  # noqa: E402

PATH = Path("profile") / "form-answers.yml"
INDENT = "  "
# Section -> the keys it takes; None takes any key, as forms differ.
SECTIONS = {
    "identity": (
        "title", "legal_first", "legal_middle", "legal_last", "preferred_name", "gender",
        "pronouns",
    ),
    "address": ("street", "city", "state", "postcode", "country"),
    "phone": ("display", "compact"),
    "links": ("linkedin", "github", "website"),
    "work_rights": ("visa", "needs_sponsorship", "notice"),
    "declarations": None,
    "consents": ("privacy_statement", "marketing_opt_ins"),
    "diversity": None,
}
SCALARS = ("schema", "flexible_work", "unknown_policy")
CONSENTS = ("accept", "decline")
BOOLS = {"true": True, "false": False}


class AnswersError(Exception):
    """A line of form-answers.yml that cannot be read."""


def _entries(text):
    """``(line number, section, key, value)`` for every answer; section "" at the top."""
    seen = set()
    section = ""
    for number, line in enumerate(text.splitlines(), start=1):
        if blank(line) or line.lstrip(" \t").startswith("#"):
            continue
        nested = line.startswith(INDENT)
        body = line[len(INDENT):] if nested else line
        key, separator, raw = body.partition(":")
        if body[:1] in (" ", "\t") or not separator or not KEY.fullmatch(key):
            raise AnswersError(
                f"{number}: want 'key: value', indented two spaces inside a section"
            )
        if nested and not section:
            raise AnswersError(f"{number}: indented line outside a section")
        if not nested:
            section = ""
        name = (section, key) if nested else ("", key)
        if name in seen:
            raise AnswersError(f"{number}: {key} is given twice")
        seen.add(name)
        rest = raw.strip(" \t")
        try:
            if nested:
                yield number, section, key, scalar(raw)
            elif key in SECTIONS:
                if not rest or rest.startswith("#"):
                    section = key
                elif rest.startswith("{"):
                    for inner, value in flow_map(raw)[0].items():
                        yield number, key, inner, value
                else:
                    raise AnswersError(f"{number}: {key} is a section: give it keys")
            elif not rest or rest.startswith("#"):
                section = key  # a section nothing reads; its lines are warned about
            else:
                yield number, "", key, "" if rest.startswith("{") else scalar(raw)
        except MetaError:
            raise AnswersError(
                f"{number}: cannot read the value of {key}: use plain text or double quotes, "
                "and keep a { } section on one line"
            ) from None


def parse(text):
    """``(answers, warnings)`` of a form-answers.yml; raises AnswersError."""
    answers = {"schema": 1, "unknown_policy": "ask"}
    warnings = []
    for number, section, key, value in _entries(text):
        label = f"{section}.{key}" if section else key
        known = (
            key in SCALARS if not section
            else section in SECTIONS and (SECTIONS[section] is None or key in SECTIONS[section])
        )
        if not known:
            warnings.append(f"{number}: unknown key {label} ignored")
            continue
        if not value:
            continue  # left blank: unknown
        if label == "schema" and value != "1":
            raise AnswersError(f"{number}: schema must be 1")
        if label == "unknown_policy" and value != "ask":
            raise AnswersError(f"{number}: unknown_policy must be ask")
        if section == "consents" and value not in CONSENTS:
            raise AnswersError(f"{number}: {label} must be {' or '.join(CONSENTS)}")
        if label == "work_rights.needs_sponsorship":
            if value not in BOOLS:
                raise AnswersError(f"{number}: {label} must be true or false")
            value = BOOLS[value]
        if label == "schema":
            continue
        if section:
            answers.setdefault(section, {})[key] = value
        else:
            answers[key] = value
    return answers, warnings


def read(workspace):
    """``(answers, warnings)`` for a Workspace; a missing file answers nothing."""
    path = Path(workspace) / PATH
    try:
        text = path.read_text(encoding="utf-8-sig")
    except FileNotFoundError:
        return parse("")[0], [f"no {path}: every answer is unknown, so ask the Owner"]
    except (OSError, UnicodeDecodeError) as error:
        raise AnswersError(f"{path}: cannot read it as UTF-8 text") from error
    try:
        answers, warnings = parse(text)
    except AnswersError as error:
        raise AnswersError(f"{path}:{error}") from None
    return answers, [f"{path}:{warning}" for warning in warnings]


def main(argv=None):
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    add_data_argument(parser)
    args = parser.parse_args(argv)
    try:
        answers, warnings = read(workspace_from_cli(args.data))
    except AnswersError as error:
        print(f"rolecall: {error}", file=sys.stderr)
        return 1
    for warning in warnings:
        print(f"rolecall: {warning}", file=sys.stderr)
    print(json.dumps(answers, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
