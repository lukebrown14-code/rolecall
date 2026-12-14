"""new-job.py --fetch-only over the recorded pages in fixtures/fetchad, against the results the
Go reader is held to (internal/sweep/tests/ad_parity_test.go). Set ROLECALL_UPDATE_FETCH_AD=1
to write them. This goes when new-job.py does; expected.json stays.
"""

import email.message
import importlib.util
import io
import json
import os
import shutil
import urllib.error
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
_SPEC = importlib.util.spec_from_file_location("nj_parity", ROOT / "plugin" / "scripts" / "new-job.py")
nj = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(nj)
PARITY = ROOT / "fixtures" / "fetchad"
META = ("role", "company", "salary", "closes", "posted", "type", "seniority", "completeness",
        "url", "aggregator_url", "original_unreachable")


class _Response:
    def __init__(self, reply):
        self.body = io.BytesIO(reply["body"].encode(reply.get("charset", "utf-8")))
        self.headers = email.message.Message()
        if reply["type"]:
            self.headers["Content-Type"] = reply["type"]

    def read(self, size=-1):
        return self.body.read(size)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def _urlopen(responses):
    def urlopen(request, timeout):
        url = request.full_url
        reply = responses[url]
        while "location" in reply:  # urllib follows redirects itself
            url = reply["location"]
            reply = responses[url]
        if reply.get("error") == "timeout":
            raise urllib.error.URLError(TimeoutError("timed out"))
        if reply.get("error"):
            raise urllib.error.URLError(OSError("connection refused"))
        if reply["status"] >= 300:
            raise urllib.error.HTTPError(url, reply["status"], "refused", {},
                                         io.BytesIO(reply["body"].encode()))
        return _Response(reply)

    return urlopen


def _fetch_only(workspace, url, capsys):
    try:
        nj.main(["--data", str(workspace), "--fetch-only", "--url", url])
    except SystemExit:
        lines = [line for line in capsys.readouterr().err.splitlines() if line.startswith("{")]
        return {"error": json.loads(lines[-1])["kind"]}
    finally:
        nj.JSON_ERRORS = False
    payload = json.loads(capsys.readouterr().out)
    return {"jd": payload["jd"], "signals": payload["signals"],
            "meta": {key: payload["meta"][key] for key in META if payload["meta"].get(key)}}


def test_new_job_reads_the_recorded_pages_as_expected(tmp_path, monkeypatch, capsys):
    cases = json.loads((PARITY / "cases.json").read_text())
    shutil.copy(PARITY / "workspace.json", tmp_path / "workspace.json")
    monkeypatch.setattr(nj.httpfetch.urllib.request, "urlopen", _urlopen(cases["responses"]))
    monkeypatch.setattr(nj, "ATS_HOSTS", (*nj.ATS_HOSTS, "ats.example.test"))
    monkeypatch.setattr(nj.aggregator, "ATS_HOSTS", (*nj.aggregator.ATS_HOSTS, "ats.example.test"))
    monkeypatch.setattr(nj.aggregator, "AGGREGATORS",
                        (*nj.aggregator.AGGREGATORS, "listing.example.test"))

    got = {
        "fetch": {c["name"]: _fetch_only(tmp_path, c["url"], capsys) for c in cases["fetch"]},
        "pages": {},
        "facts": [],
    }
    for case in cases["pages"]:
        text, meta = nj.html_to_job(case["html"], ats=case["ats"])
        got["pages"][case["name"]] = {"text": text, "meta": {k: v for k, v in meta.items() if v}}
    for case in cases["facts"]:
        facts = nj.extract_facts(case["text"], case["role"])
        got["facts"].append({k: v for k, v in facts.items() if v})

    rendered = json.dumps(got, indent=1, ensure_ascii=False) + "\n"
    golden = PARITY / "expected.json"
    if os.environ.get("ROLECALL_UPDATE_FETCH_AD"):
        golden.write_text(rendered)
    assert got == json.loads(golden.read_text())
