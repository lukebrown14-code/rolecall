import importlib.util
import json
from pathlib import Path

SCRIPT = Path(__file__).resolve().parent.parent / "test-report.py"
spec = importlib.util.spec_from_file_location("test_report", SCRIPT)
report = importlib.util.module_from_spec(spec)
spec.loader.exec_module(report)

PKG = "github.com/lukebrown14-code/rolecall/internal/documents/tests"


def write(tmp_path, events):
    path = tmp_path / "test.json"
    path.write_text("\n".join(json.dumps(event) for event in events) + "\n")
    return str(path)


def skip_events(test="TestNeedsTypst", reason="typst not installed"):
    return [
        {"Action": "run", "Package": PKG, "Test": test},
        {"Action": "output", "Package": PKG, "Test": test, "Output": f"    x_test.go:21: {reason}\n"},
        {"Action": "skip", "Package": PKG, "Test": test},
    ]


def test_lists_a_skip_with_its_reason_and_does_not_fail_by_default(tmp_path, capsys):
    path = write(tmp_path, skip_events() + [{"Action": "pass", "Package": PKG, "Test": "TestOk"}])
    assert report.main([path]) == 0
    out = capsys.readouterr().out
    assert "1 passed, 1 skipped, 0 failed" in out
    assert "TestNeedsTypst: typst not installed" in out


def test_fail_on_skip_fails_when_a_test_skipped(tmp_path, capsys):
    assert report.main([write(tmp_path, skip_events()), "--fail-on-skip"]) == 1
    assert "none may skip" in capsys.readouterr().out


def test_fail_on_skip_passes_when_nothing_skipped(tmp_path):
    path = write(tmp_path, [{"Action": "pass", "Package": PKG, "Test": "TestOk"}])
    assert report.main([path, "--fail-on-skip"]) == 0


def test_prints_the_output_of_a_failed_test(tmp_path, capsys):
    events = [
        {"Action": "output", "Package": PKG, "Test": "TestBad", "Output": "boom\n"},
        {"Action": "fail", "Package": PKG, "Test": "TestBad"},
        {"Action": "fail", "Package": PKG},
    ]
    assert report.main([write(tmp_path, events)]) == 0
    out = capsys.readouterr().out
    assert "boom" in out and "0 passed, 0 skipped, 1 failed" in out


def test_a_package_that_fails_to_build_is_reported(tmp_path, capsys):
    events = [
        {"Action": "output", "Package": PKG, "Output": "undefined: New\n"},
        {"Action": "fail", "Package": PKG},
    ]
    report.main([write(tmp_path, events)])
    out = capsys.readouterr().out
    assert "undefined: New" in out and "(package)" in out


def test_writes_the_job_summary(tmp_path, monkeypatch):
    summary = tmp_path / "summary.md"
    monkeypatch.setenv("GITHUB_STEP_SUMMARY", str(summary))
    report.main([write(tmp_path, skip_events())])
    assert "Skipped tests (1)" in summary.read_text()
