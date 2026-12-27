"""The place names the Sweep reads a job's location with."""

import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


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
