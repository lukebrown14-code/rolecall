"""Tests for plugin/scripts/build.py.

The unit cases drive the module directly with Typst and PDFs stubbed out; the
CLI cases run the script as a subprocess against a temp copy of
``fixtures/workspace`` with fake ``pandoc``/``typst``/``pdftotext`` binaries, so
nothing here needs the real toolchain or the network.
"""

import importlib.util
import os
import re
import shutil
import subprocess
import sys
from collections import Counter
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "plugin" / "scripts" / "build.py"
FIXTURE = ROOT / "fixtures" / "workspace"

spec = importlib.util.spec_from_file_location("build", SCRIPT)
build = importlib.util.module_from_spec(spec)
spec.loader.exec_module(build)


PROFILE = """# Master Profile

## Headlines (approved per track)

| Track | Headline |
| :-- | :-- |
| SWE | Full Stack Software Engineer |
| SA | Software Engineer \\| Solutions Architecture |

## Experience

### Acme — Sydney, AU

**Dates:** 2022 – 2025
**Canonical title:** Software Engineer

- Lifted unit coverage from **70% to 80%**

## Key Skills keyword pool

Python, Go, Docker

## Metrics register

| Metric | Value |
| :-- | :-- |
| Coverage | 70% → 80% |
| Years | 4+ |

## Facts that are NOT available

- No cloud certifications
- No Kubernetes production experience
- No SOAR or security incident management platform experience
"""


@pytest.fixture
def data(tmp_path, monkeypatch):
    monkeypatch.setattr(build, "DATA", tmp_path)
    (tmp_path / "profile").mkdir()
    (tmp_path / "profile" / "master-profile.md").write_text(PROFILE)
    return tmp_path


# A Profile with a Contact table. The fields are fictional: the build must
# take name, contact line and filenames from here, never from constants.
CONTACT_PROFILE = """# Master Profile — Alex Quinn

## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |
| Phone | +61 400 000 000 |
| Location | Brisbane, QLD |
| LinkedIn | linkedin.com/in/alexquinn |
| GitHub | github.com/alexquinn |
| Work rights | Full working rights in Australia |

## Headlines (approved per track)

| Track | Headline |
| :-- | :-- |
| SWE | Full Stack Software Engineer |

## Experience

### Acme — Brisbane, AU

**Dates:** Ongoing
**Canonical title:** Developer

- Built services in Python with Docker, SQL, Git, REST, CI/CD, Testing and Linux.

## Key Skills keyword pool

Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux

## Facts that are NOT available

- No Kubernetes production experience
"""


def meta_text(resume_only=None, status="Lead", extra="legacy_key: \"kept\" # unknown\n"):
    text = (
        "schema: 1\n"
        "title: Developer\n"
        "company: Acme\n"
        "track: SWE\n"
        "url: https://example.test/acme\n"
        + extra
    )
    if resume_only is not None:
        text += f"resume_only: {resume_only}\n"
    text += f"status_log:\n  - {{status: {status}, at: 2026-09-24T01:00:00Z}}\n"
    return text


# --- resume_only gate ----------------------------------------------------------


@pytest.mark.parametrize(
    "value,allowed",
    [(None, False), ('""', False), ('"false"', False), ('"true"', True), ("true", True)],
)
def test_empty_letter_requires_explicit_resume_only(tmp_path, value, allowed):
    letter = tmp_path / "cover-letter.md"
    letter.write_text("  \n")
    (tmp_path / "meta.yml").write_text(meta_text(resume_only=value))
    application = build.meta_module.rescan(tmp_path)
    if allowed:
        build.check_letter_present(application, letter.read_text())
    else:
        with pytest.raises(SystemExit):
            build.check_letter_present(application, letter.read_text())


def test_resume_only_builds_resume_with_empty_letter(tmp_path, monkeypatch):
    job = tmp_path / "jobs" / "SWE" / "acme"
    job.mkdir(parents=True)
    (job / "jd.md").write_text("Acme needs a developer.\n")
    (job / "resume.md").write_text("Resume text")
    (job / "cover-letter.md").write_text(" \n")
    (job / "meta.yml").write_text(meta_text(resume_only='"true"'))
    (tmp_path / "workspace.json").write_text('{"contactOmit": {"SWE": ["GitHub"]}}')
    (tmp_path / "profile").mkdir()
    (tmp_path / "profile" / "master-profile.md").write_text(CONTACT_PROFILE)
    monkeypatch.setattr(build, "need", lambda *args: None)
    monkeypatch.setattr(build, "run_gates", lambda *args: None)
    monkeypatch.setattr(build, "ats_check", lambda *args: None)
    monkeypatch.setattr(sys, "argv", ["build.py", str(job), "--data", str(tmp_path)])

    def make_pdf(md_text, md_name, template, output, subs):
        assert "linkedin.com/in/alexquinn" in subs["CONTACT"]
        assert "github.com/alexquinn" not in subs["CONTACT"]
        output.write_text("pdf")
        return output

    monkeypatch.setattr(build, "build", make_pdf)
    build.main()
    # The filename carries the Profile's name, not a hardcoded one.
    assert [p.name for p in (job / "out").glob("*.pdf")] == [
        "Alex Quinn Resume Acme Developer.pdf"
    ]
    # Lead -> Draft after PDFs.
    assert "status: Draft" in (job / "meta.yml").read_text()


# --- contact gate -------------------------------------------------------------


def test_contact_failure_accepts_matching_text():
    text = "Alex Quinn\n" + "alex.quinn" + "@example.test\n"
    assert build.contact_failure(text, "Alex Quinn", "alex.quinn@example.test") is None


def test_contact_failure_matches_the_name_case_insensitively():
    assert (
        build.contact_failure(
            "ALEX QUINN\n" + "alex.quinn" + "@example.test\n", "Alex Quinn", "alex.quinn@example.test"
        )
        is None
    )


def test_contact_failure_reports_a_wrong_name():
    reason = build.contact_failure(
        "Sam Rivers\n" + "alex.quinn" + "@example.test\n", "Alex Quinn", "alex.quinn@example.test"
    )
    assert "Alex Quinn" in reason


def test_contact_failure_reports_a_missing_email():
    reason = build.contact_failure(
        "Alex Quinn\n", "Alex Quinn", "alex.quinn@example.test"
    )
    assert "alex.quinn@example.test" in reason


def test_build_fails_and_names_the_missing_contact_field(tmp_path, monkeypatch):
    monkeypatch.setattr(build, "need", lambda *args: None)
    (tmp_path / "profile").mkdir()
    (tmp_path / "profile" / "master-profile.md").write_text(
        "# Master Profile\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n"
        "| Name | Alex Quinn |\n"
    )
    monkeypatch.setattr(
        sys, "argv", ["build.py", str(tmp_path / "jobs" / "SWE" / "acme"), "--data", str(tmp_path)]
    )
    with pytest.raises(SystemExit) as e:
        build.main()
    assert "Email" in str(e.value)


# --- document fixtures ---------------------------------------------------------

CHECK_JD = "Acme needs a developer to own Python services.\n"
CHECK_RESUME = (
    "# Alex Quinn\n\n## Professional Summary\n\n"
    "Backend developer who ships Python services.\n\n"
    "## Key Skills\n\nPython, Docker, SQL, Git, REST, CI/CD, Testing, Linux\n\n"
    "## Professional Experience\n\n"
    "### Developer — Acme | Ongoing\n\n"
    "- Built services in Python with Docker, SQL, Git and REST, owning CI/CD and Testing on Linux.\n"
)
CHECK_LETTER = (
    "# Alex Quinn\n\nAcme — Developer\n\nDear Acme team,\n\n"
    "Acme needs a developer to own Python services, and that is the shape of my recent work.\n\n"
    "One practical note: I hold full working rights in Australia.\n\n"
    "Kind regards,\nAlex Quinn\n"
)


# --- one read per input --------------------------------------------------------

def test_build_reads_each_input_once_per_run(tmp_path, monkeypatch):
    """A run reads the Profile and every source Document exactly once."""
    job = tmp_path / "jobs" / "SWE" / "acme"
    job.mkdir(parents=True)
    (job / "jd.md").write_text(CHECK_JD)
    (job / "resume.md").write_text(CHECK_RESUME)
    (job / "cover-letter.md").write_text(CHECK_LETTER)
    (job / "meta.yml").write_text(meta_text())
    # Ready documents: meta.rescan then never reads resume.md itself, so the
    # count below is the build's own reads alone.
    out = job / "out"
    out.mkdir()
    (out / "Alex Quinn Resume Acme Developer.pdf").write_text("pdf")
    (out / "Alex Quinn Acme Developer Cover Letter.pdf").write_text("pdf")
    (tmp_path / "profile").mkdir()
    (tmp_path / "profile" / "master-profile.md").write_text(CONTACT_PROFILE)
    (tmp_path / "profile" / "projects.md").write_text("")
    monkeypatch.setattr(build, "need", lambda *args: None)
    monkeypatch.setattr(build, "ats_check", lambda *args: None)

    def make_pdf(md_text, md_name, template, output, subs):
        output.write_text("pdf")
        return output

    monkeypatch.setattr(build, "build", make_pdf)
    monkeypatch.setattr(sys, "argv", ["build.py", str(job), "--data", str(tmp_path)])

    reads = Counter()
    real = Path.read_text

    def counting(path, *args, **kwargs):
        reads[Path(path)] += 1
        return real(path, *args, **kwargs)

    monkeypatch.setattr(Path, "read_text", counting)
    build.main()

    for path in (
        tmp_path / "profile" / "master-profile.md",
        tmp_path / "profile" / "projects.md",
        job / "jd.md",
        job / "resume.md",
        job / "cover-letter.md",
    ):
        assert reads[path] == 1, f"{path.name} read {reads[path]} times"


# --- titlecase -----------------------------------------------------------------


@pytest.mark.parametrize(
    "raw,want",
    [
        ("software engineer", "Software Engineer"),
        ("head of the platform", "Head of the Platform"),
        ("UpGuard cyber-security", "UpGuard Cyber Security"),
        ("(cyber analyst)", "(Cyber Analyst)"),
        ("AWS_engineer", "AWS Engineer"),
    ],
)
def test_titlecase(raw, want):
    assert build.titlecase(raw) == want


# --- fit_verdict ---------------------------------------------------------------


def test_fit_verdict_shapes(tmp_path):
    (tmp_path / "fit.md").write_text("**Verdict: Strong — apply**\n")
    assert build.fit_verdict(tmp_path) == "Strong — apply"
    (tmp_path / "fit.md").write_text("## Verdict: **Worth applying.**\n")
    assert build.fit_verdict(tmp_path) == "Worth applying"


def test_fit_verdict_missing_or_empty(tmp_path):
    assert build.fit_verdict(tmp_path) == "—"
    (tmp_path / "fit.md").write_text("  \n")
    assert build.fit_verdict(tmp_path) == "—"


# --- key skills ----------------------------------------------------------------


def resume(skills, body="Built services in Python with Docker and tests. Went going gone."):
    return (
        f"# Alex Quinn\n\n## Professional Summary\n\nText.\n\n## Key Skills\n\n{skills}\n\n"
        f"## Professional Experience\n\n{body}\n"
    )


EIGHT = "Python, Docker, SQL, Git, REST, CI/CD, Java, Linux"


def test_kw_in_word_boundaries():
    assert not build.kw_in("Go", "going to the gold")
    assert build.kw_in("Go", "services written in Go.")
    assert not build.kw_in("Java", "JavaScript")
    assert build.kw_in("CI/CD", "own the CI/CD pipeline")


def test_key_skills_ok(data):
    text = resume(EIGHT, "Python Docker SQL Git REST CI/CD Java Linux")
    build.check_key_skills(text, PROFILE)


def test_key_skills_go_not_evidenced_by_going(data):
    text = resume(
        "Python, Docker, SQL, Git, REST, CI/CD, Java, Rust",
        "Python Docker SQL Git REST CI/CD Java Rusty",
    )
    with pytest.raises(SystemExit) as e:
        build.check_key_skills(text, PROFILE)
    assert "Rust" in str(e.value)


def test_key_skills_count_range(data):
    text = resume("Python, Docker, Git", "Python Docker Git")
    with pytest.raises(SystemExit) as e:
        build.check_key_skills(text, PROFILE)
    assert "3 keywords" in str(e.value)


def test_key_skills_block_missing_is_error(data):
    text = "# Alex Quinn\n\n## Professional Summary\n\nText.\n"
    with pytest.raises(SystemExit) as e:
        build.check_key_skills(text, PROFILE)
    assert "Key Skills" in str(e.value)


def test_key_skills_not_evidenced_by_gap_list(data):
    text = resume(
        "Python, Docker, SQL, Git, REST, CI/CD, Java, Kubernetes",
        "Python Docker SQL Git REST CI/CD Java",
    )
    with pytest.raises(SystemExit):
        build.check_key_skills(text, PROFILE)


# --- word count ----------------------------------------------------------------


def test_letter_word_count_and_cap(tmp_path):
    text = "# Alex Quinn\n\n" + " ".join(["word"] * 100) + "\n"
    assert build.letter_word_count(text) == 100
    text = "# Alex Quinn\n\n" + " ".join(["word"] * (build.LETTER_MAX_WORDS + 1)) + "\n"
    with pytest.raises(SystemExit):
        build.check_letter_length(text)


# --- fact gate -----------------------------------------------------------------


def test_fact_gate_numbers():
    ok = "Lifted coverage from 70% to 80% over 4+ years at Acme, 2022 – 2025."
    assert build.fact_errors(ok, "resume", PROFILE) == []
    bad = build.fact_errors("Cut costs by 45% and led 12 engineers.", "resume", PROFILE)
    assert any("45%" in e for e in bad) and any("'12'" in e for e in bad)


def test_fact_gate_allows_a_manual_project_written_without_github():
    projects = "## Atlas\n\n**Dates:** 2024 – 2025\n\n- Scaled the service to 1,240 users.\n"
    assert build.fact_errors("Scaled the service to 1,240 users.", "resume", PROFILE, projects) == []
    assert build.fact_errors("Scaled the service to 9,999 users.", "resume", PROFILE, projects) != []


def test_fact_gate_not_available_and_placeholders():
    errs = build.fact_errors("Ran Kubernetes in production. TODO fix [Company]", "resume", PROFILE)
    assert any("Kubernetes" in e for e in errs)
    assert any("TODO" in e for e in errs) and any("[Company]" in e for e in errs)


def test_fact_gate_letter_may_own_a_gap():
    txt = "One gap to state directly: I have not run services on Kubernetes."
    assert build.fact_errors(txt, "letter", PROFILE) == []
    assert build.fact_errors(txt, "resume", PROFILE) != []


def test_fact_gate_experience_headings():
    good = (
        "## Professional Experience\n\n"
        "### Software Engineer — Acme, Sydney, AU | 2022 – 2025\n"
    )
    assert build.fact_errors(good, "resume", PROFILE) == []
    bad = "## Professional Experience\n\n### Software Engineer — Initech | 2022 – 2025\n"
    assert any("Initech" in e for e in build.fact_errors(bad, "resume", PROFILE))
    wrong = good.replace("2022 – 2025", "2021 – 2025")
    assert any("dates" in e for e in build.fact_errors(wrong, "resume", PROFILE))


def test_headline_gate():
    assert build.check_headline("Full Stack Software Engineer", "", PROFILE) == []
    assert build.check_headline("Staff Wizard | Magic", "Software Engineer", PROFILE)
    assert build.check_headline("Platform Engineer | Cloud", "We need a Platform Engineer", PROFILE) == []


def test_headline_preserves_an_escaped_pipe():
    profile = "## Headlines\n| Track | Headline |\n| Analyst | Analyst \\| Systems Consulting |\n"
    assert build.headline_for(profile, "Analyst") == "Analyst | Systems Consulting"


def test_contact_omit_rejects_malformed_config():
    from workspace import Config

    assert Config({"contactOmit": {"Analyst": ["GitHub"]}}).contact_omit == {"Analyst": ["GitHub"]}
    for value in ([], {"Analyst": "GitHub"}, {"Analyst": [1]}):
        assert Config({"contactOmit": value}).contact_omit == {}


# --- cover letter checks -------------------------------------------------------

LETTER = (
    "Acme Pty Ltd — Developer (Ref 123)\n\nDear Sam,\n\nBody about Acme.\n\n"
    "One practical note: working rights run six months.\n\nKind regards,\nAlex Quinn\n"
)


def test_letter_checks_pass():
    assert build.letter_errors(LETTER, "Acme Pty Ltd") == []


def test_letter_checks_fail():
    errs = build.letter_errors(LETTER.replace("Acme", "Zed"), "Acme")
    assert any("not mentioned" in e for e in errs)
    errs = build.letter_errors(LETTER + "\nOne practical note: again.", "Acme")
    assert any("2 times" in e for e in errs)
    errs = build.letter_errors(LETTER.replace("Body", "I am passionate about code. Body"), "Acme")
    assert any("passionate" in e for e in errs)
    # The style guide says when to leave the note out, so a letter without one passes.
    assert build.letter_errors("Dear Sam,\n\nAcme.\n", "Acme") == []


# --- CLI seam: fixtures copy, fake toolchain -----------------------------------


FAKE_PDF_TEXT = (
    "Alex Quinn\nalex.quinn" + "@example.test\nPROFESSIONAL SUMMARY\n"
    "Backend developer who ships Python services.\nKEY SKILLS\n"
    "Python \u00b7 Docker \u00b7 SQL \u00b7 Git \u00b7 REST \u00b7 CI/CD \u00b7 Testing \u00b7"
    "\nLinux\nPROFESSIONAL EXPERIENCE\n"
    "Developer \u2014 Acme Ongoing\n"
)
FAKE_PDFFONTS = (
    "name                                 type              encoding         emb sub uni\n"
    "------------------------------------ ----------------- ---------------- --- --- ---\n"
    "ABCDEF+HankenGrotesk-Regular         CID TrueType      Identity-H       yes yes yes\n"
)


def fake_tools(tmp_path):
    """Fake pandoc/typst/pdftotext so the CLI runs without the real toolchain."""
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    (bin_dir / "pandoc").write_text("#!/bin/sh\ncat\n")
    (bin_dir / "typst").write_text(
        '#!/bin/sh\nfor arg; do last="$arg"; case "$arg" in *.typ) source="$arg";; esac; done\n'
        'cp "$(dirname "$source")/templates/brand.typ" "$ROLECALL_TEST_BRAND_CAPTURE"\n'
        'cat "$source" >> "$ROLECALL_TEST_SOURCE_CAPTURE"\n'
        'printf "pdf" > "$last"\n'
    )
    # What the real tools print for CHECK_RESUME: the Contact, each heading on its own
    # line, the role with its dates, and every font embedded.
    (bin_dir / "pdftotext").write_text(
        "#!/bin/sh\nprintf '" + FAKE_PDF_TEXT.replace("\n", "\\n") + "\\f'\n"
    )
    (bin_dir / "pdffonts").write_text("#!/bin/sh\nprintf '" + FAKE_PDFFONTS.replace("\n", "\\n") + "'\n")
    for name in ("pandoc", "typst", "pdftotext", "pdffonts"):
        (bin_dir / name).chmod(0o755)
    return bin_dir


def cli_workspace(tmp_path, status="Lead"):
    workspace = tmp_path / "workspace"
    shutil.copytree(FIXTURE, workspace)
    (workspace / "profile").mkdir(exist_ok=True)
    (workspace / "profile" / "master-profile.md").write_text(CONTACT_PROFILE)
    folder = workspace / "jobs" / "SWE" / "acme-developer"
    folder.mkdir()
    (folder / "meta.yml").write_text(meta_text(status=status))
    (folder / "jd.md").write_text(CHECK_JD)
    (folder / "resume.md").write_text(CHECK_RESUME)
    (folder / "cover-letter.md").write_text(CHECK_LETTER)
    return workspace, folder


def run_cli(tmp_path, workspace, folder, *args):
    bin_dir = fake_tools(tmp_path)
    env = dict(os.environ)
    env["PATH"] = f"{bin_dir}:{env['PATH']}"
    env["ROLECALL_TEST_BRAND_CAPTURE"] = str(tmp_path / "captured-brand.typ")
    env["ROLECALL_TEST_SOURCE_CAPTURE"] = str(tmp_path / "captured-sources.typ")
    return subprocess.run(
        [sys.executable, str(SCRIPT), str(folder), "--data", str(workspace), *args],
        capture_output=True,
        text=True,
        env=env,
    )


def test_cli_build_uses_workspace_brand_typ_when_present(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    custom_brand = "// Workspace's own design\n#let band = rgb(\"#123456\")\n"
    (workspace / "brand.typ").write_text(custom_brand)

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    assert (tmp_path / "captured-brand.typ").read_text() == custom_brand


def test_cli_build_falls_back_to_plugin_brand_typ(tmp_path):
    workspace, folder = cli_workspace(tmp_path)

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    plugin_brand = (ROOT / "plugin" / "templates" / "brand.typ").read_text()
    assert (tmp_path / "captured-brand.typ").read_text() == plugin_brand


def test_cli_build_prefers_templates_folder_brand_over_root_brand(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    (workspace / "brand.typ").write_text("// root brand\n")
    (workspace / "templates").mkdir()
    (workspace / "templates" / "brand.typ").write_text("// templates-folder brand\n")

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    assert (tmp_path / "captured-brand.typ").read_text() == "// templates-folder brand\n"
    assert "templates: Workspace templates/brand.typ" in result.stdout


@pytest.mark.parametrize("name", ["resume.typ", "cover-letter.typ"])
def test_cli_build_uses_a_workspace_document_template(tmp_path, name):
    workspace, folder = cli_workspace(tmp_path)
    plugin_template = (ROOT / "plugin" / "templates" / name).read_text()
    (workspace / "templates").mkdir()
    (workspace / "templates" / name).write_text("// Workspace's own " + name + "\n" + plugin_template)

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    sources = (tmp_path / "captured-sources.typ").read_text()
    assert "// Workspace's own " + name in sources
    assert sources.count("#import \"/templates/brand.typ\"") == 2
    assert "templates: Workspace templates/" + name in result.stdout


def test_cli_build_without_overrides_names_none(tmp_path):
    workspace, folder = cli_workspace(tmp_path)

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    assert "templates: Workspace" not in result.stdout


def draft_entries(text):
    return re.findall(r"status: Draft", text)


def without_appended_draft(text):
    return re.sub(r"^  - \{status: Draft, at: [^}]+\}\n", "", text, flags=re.M)


def test_cli_lead_build_appends_one_draft_and_names_pdfs(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    before = (folder / "meta.yml").read_text()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    assert sorted(p.name for p in (folder / "out").glob("*.pdf")) == [
        "Alex Quinn Acme Developer Cover Letter.pdf",
        "Alex Quinn Resume Acme Developer.pdf",
    ]
    after = (folder / "meta.yml").read_text()
    assert draft_entries(after) == ["status: Draft"]
    # Unknown keys and inline comments survive byte for byte; only the appended
    # status entry is new.
    assert without_appended_draft(after) == before
    assert "legacy_key: \"kept\" # unknown" in after


@pytest.mark.parametrize("status", ["Draft", "Applied"])
def test_cli_non_lead_build_writes_pdfs_and_no_status_entry(tmp_path, status):
    workspace, folder = cli_workspace(tmp_path, status=status)
    before = (folder / "meta.yml").read_text()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    assert (folder / "out" / "Alex Quinn Resume Acme Developer.pdf").exists()
    after = (folder / "meta.yml").read_text()
    assert after == before
    assert after.count("status:") == before.count("status:")


def test_cli_gate_failure_writes_no_pdf_and_no_status(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    (folder / "resume.md").write_text("# Alex Quinn\n\n## Professional Summary\n\nText.\n")
    before = (folder / "meta.yml").read_text()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode != 0
    assert "Key Skills" in result.stderr
    assert not list((folder / "out").glob("*.pdf"))
    assert (folder / "meta.yml").read_text() == before


def test_cli_later_letter_gate_failure_leaves_no_out_and_no_status(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    # The resume is valid; only the letter breaks a gate. The resume must not
    # be left behind as a PDF, and out/ must not even be created.
    (folder / "cover-letter.md").write_text(
        CHECK_LETTER.replace(
            "Acme needs a developer to own Python services, and that is the shape of my recent work.",
            "I am passionate about Python services.",
        )
    )
    before = (folder / "meta.yml").read_text()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode != 0
    assert "banned phrase" in result.stderr
    assert not (folder / "out").exists()
    assert not list(folder.glob(".build-*"))
    assert (folder / "meta.yml").read_text() == before


def test_cli_later_resume_skill_gate_failure_leaves_no_out(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    # The letter is valid; the resume has no Key Skills block.
    (folder / "resume.md").write_text("# Alex Quinn\n\n## Professional Summary\n\nText.\n")
    before = (folder / "meta.yml").read_text()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode != 0
    assert "Key Skills" in result.stderr
    assert not (folder / "out").exists()
    assert (folder / "meta.yml").read_text() == before


def test_cli_creates_no_tracker_no_sent_and_no_legacy_keys(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    remnant = workspace / "jobs" / "SWE" / "TRACKER.md"
    remnant_before = remnant.read_bytes()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode == 0, result.stderr + result.stdout
    assert not (workspace / "jobs" / "TRACKER.md").exists()
    assert remnant.read_bytes() == remnant_before
    assert not (folder / "sent").exists()
    after = (folder / "meta.yml").read_text()
    for key in ("applied", "followup", "contact", "salary", "outcome", "outcome_date",
                "rejection_reason"):
        assert f"{key}:" not in after


def test_cli_malformed_meta_is_refused_before_any_output(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    (folder / "meta.yml").write_text("schema: 1\ntitle: Developer\nstatus_log:\n")
    before = (folder / "meta.yml").read_bytes()

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode != 0
    assert "malformed" in result.stderr
    assert not (folder / "out").exists()
    assert (folder / "meta.yml").read_bytes() == before


# --- Markdown line breaks (#217) -------------------------------------------------


@pytest.mark.parametrize(
    "line",
    ["Kind regards,", "Regards,", "Yours sincerely,", "Many thanks,", "Thank you,", "Dear Sam Lee,"],
)
def test_keep_line_breaks_after_a_salutation_or_sign_off(line):
    text = f"Body.\n\n{line}\nAlex Quinn\n"

    assert build.keep_line_breaks(text) == f"Body.\n\n{line}\\\nAlex Quinn\n"


def test_keep_line_breaks_between_consecutive_bold_lines():
    text = "**Languages:** Python, Go\n**Cloud:** AWS\n**Data:** SQL\n\nNext paragraph\n"

    assert build.keep_line_breaks(text) == (
        "**Languages:** Python, Go\\\n**Cloud:** AWS\\\n**Data:** SQL\n\nNext paragraph\n"
    )


@pytest.mark.parametrize(
    "text",
    [
        "Kind regards,\n\nAlex Quinn\n",  # already its own paragraph
        "Thanks, Sam, for the call\nand the notes\n",  # a sentence, not a sign-off
        "- Built services,\n  and **owned** them\n",  # a wrapped list item
        "```\n**a**\n**b**\n```\n",  # code is left alone
        "Kind regards,\\\nAlex Quinn\n",  # already broken
    ],
)
def test_keep_line_breaks_leaves_other_text_alone(text):
    assert build.keep_line_breaks(text) == text


# --- build --cv (#216) -------------------------------------------------------------


def cv_workspace(tmp_path, general_row=True):
    workspace, _folder = cli_workspace(tmp_path)
    profile = workspace / "profile" / "master-profile.md"
    if general_row:
        profile.write_text(
            profile.read_text().replace(
                "| SWE | Full Stack Software Engineer |",
                "| SWE | Full Stack Software Engineer |\n| General | Software Engineer |",
            )
        )
    (workspace / "cv").mkdir()
    (workspace / "cv" / "general.md").write_text(CHECK_RESUME)
    (workspace / "cv" / "master.md").write_text(CHECK_RESUME)
    return workspace


def run_cv(tmp_path, workspace, *args):
    bin_dir = fake_tools(tmp_path)
    env = dict(os.environ)
    env["PATH"] = f"{bin_dir}:{env['PATH']}"
    env["ROLECALL_TEST_BRAND_CAPTURE"] = str(tmp_path / "captured-brand.typ")
    env["ROLECALL_TEST_SOURCE_CAPTURE"] = str(tmp_path / "captured-sources.typ")
    return subprocess.run(
        [sys.executable, str(SCRIPT), "--data", str(workspace), *args],
        capture_output=True,
        text=True,
        env=env,
    )


def test_cv_general_builds_with_the_general_headline(tmp_path):
    workspace = cv_workspace(tmp_path)

    result = run_cv(tmp_path, workspace, "--cv", "general")

    assert result.returncode == 0, result.stderr + result.stdout
    out = workspace / "cv" / "out" / "general"
    assert [p.name for p in out.iterdir()] == ["Alex Quinn Resume.pdf"]
    source = (tmp_path / "captured-sources.typ").read_text()
    assert 'headline: "Software Engineer"' in source
    assert "key skills:" in result.stdout and "facts: ok" in result.stdout


@pytest.mark.parametrize("name", ["master", "cv/master.md", "master.md"])
def test_cv_other_names_build_beside_general_with_an_explicit_headline(tmp_path, name):
    workspace = cv_workspace(tmp_path, general_row=False)

    result = run_cv(tmp_path, workspace, "--cv", name, "--headline", "Principal Engineer")

    assert result.returncode == 0, result.stderr + result.stdout
    out = workspace / "cv" / "out" / "master"
    assert [p.name for p in out.iterdir()] == ["Alex Quinn Resume Master.pdf"]
    assert 'headline: "Principal Engineer"' in (tmp_path / "captured-sources.typ").read_text()


def test_cv_replaces_the_pdf_an_earlier_build_left(tmp_path):
    workspace = cv_workspace(tmp_path)
    out = workspace / "cv" / "out" / "general"
    out.mkdir(parents=True)
    (out / "Old Name Resume.pdf").write_text("old")

    result = run_cv(tmp_path, workspace, "--cv", "general")

    assert result.returncode == 0, result.stderr + result.stdout
    assert [p.name for p in out.iterdir()] == ["Alex Quinn Resume.pdf"]


def test_cv_without_a_general_headline_or_headline_flag_fails(tmp_path):
    workspace = cv_workspace(tmp_path, general_row=False)

    result = run_cv(tmp_path, workspace, "--cv", "general")

    assert result.returncode != 0
    assert "no General row in its ## Headlines table" in result.stderr
    assert not (workspace / "cv" / "out").exists()


def test_cv_gate_failure_leaves_no_pdf(tmp_path):
    workspace = cv_workspace(tmp_path)
    (workspace / "cv" / "general.md").write_text("# Alex Quinn\n\nNo skills block.\n")

    result = run_cv(tmp_path, workspace, "--cv", "general")

    assert result.returncode != 0
    assert "cv/general.md has no '## Key Skills' block" in result.stderr
    assert not (workspace / "cv" / "out").exists()


@pytest.mark.parametrize(
    "args,error",
    [
        (["--cv", "missing"], "no CV at"),
        (["--cv", "../secret"], "name a CV in cv/"),
        (["--cv", "general", "jobs/SWE/acme-developer"], "not both"),
        (["--headline", "X", "jobs/SWE/acme-developer"], "--headline applies only with --cv"),
        ([], "give an Application folder or --cv NAME"),
    ],
)
def test_cv_refuses_bad_arguments(tmp_path, args, error):
    workspace = cv_workspace(tmp_path)

    result = run_cv(tmp_path, workspace, *args)

    assert result.returncode != 0
    assert error in result.stderr


def test_cv_build_writes_no_application_files(tmp_path):
    workspace = cv_workspace(tmp_path)
    before = sorted(str(p.relative_to(workspace)) for p in workspace.rglob("*"))

    result = run_cv(tmp_path, workspace, "--cv", "general")

    assert result.returncode == 0, result.stderr + result.stdout
    after = sorted(str(p.relative_to(workspace)) for p in workspace.rglob("*"))
    assert sorted(set(after) - set(before)) == [
        "cv/out",
        "cv/out/general",
        "cv/out/general/Alex Quinn Resume.pdf",
    ]


# --- URL check -------------------------------------------------------------------


def _fetcher(table):
    """None answers, a status raises that HTTP error, 0 is a connection failure."""

    def fetch(url, timeout=0, max_bytes=0):
        outcome = table[url]
        if outcome is not None:
            raise build.urlcheck.httpfetch.FetchError(f"{url} -- boom", status=outcome or None)

    return fetch


def test_build_fails_on_a_dead_link_naming_url_and_document():
    fetcher = _fetcher({"https://gone.test/x": 404})
    with pytest.raises(SystemExit) as exit_info:
        build.check_urls({"resume.md": "See https://gone.test/x"}, fetcher)
    message = str(exit_info.value)
    assert "https://gone.test/x" in message and "resume.md" in message


def test_build_warns_only_for_blocked_sites_and_for_no_network(capsys):
    build.check_urls({"resume.md": "https://bot.test"}, _fetcher({"https://bot.test": 999}))
    assert "could not be verified" in capsys.readouterr().out
    build.check_urls(
        {"resume.md": "https://a.test https://b.test"},
        _fetcher({"https://a.test": 0, "https://b.test": 0}),
    )
    assert "no URL could be reached" in capsys.readouterr().out



# --- ATS check (#215) --------------------------------------------------------------

ATS_RESUME = (
    "# Alex Quinn\n\n## Professional Summary\n\nText.\n\n## Key Skills\n\nPython, Infrastructure as Code, Go\n\n"
    "## Professional Experience\n\n### Developer — Acme | Mar 2021 – Present\n\n- Built it.\n\n"
    "### Senior Platform Reliability Engineer — Very Long Employer Name | 2018 -- 2021\n\n"
    "## Education\n\n### Bachelor of IT — QUT\n"
)
ATS_TEXT = (
    "Alex Quinn\nPROFESSIONAL SUMMARY\nText.\nKEY SKILLS\nPython · Infrastructure as\nCode · Go\n"
    "PROFESSIONAL EXPERIENCE\n"
    "Developer — Acme Mar 2021 – Present\n• Built it.\n"
    "Senior Platform Reliability Engineer — Very Long\nEmployer Name 2018 – 2021\n"
    "EDUCATION\nBachelor of IT — QUT\n"
)
FONTS_OK = (
    "name                                 type              encoding         emb sub uni object ID\n"
    "------------------------------------ ----------------- ---------------- --- --- --- ---------\n"
    "SLHUIZ+HankenGrotesk-Bold            CID TrueType      Identity-H       yes yes yes     71  0\n"
)


def test_ats_problems_passes_clean_text():
    assert build.ats_problems(ATS_RESUME, ATS_TEXT, ATS_TEXT, FONTS_OK) == []


def test_ats_dates_off_the_role_line_fail():
    text = ATS_TEXT.replace("Developer — Acme Mar 2021 – Present", "Developer — Acme\nMar 2021 – Present")

    assert build.ats_problems(ATS_RESUME, text, text, FONTS_OK) == [
        "the dates of 'Developer — Acme' are not on its line in the PDF text"
    ]


def test_ats_role_missing_from_the_text_fails():
    text = ATS_TEXT.replace("Developer — Acme", "Developer\nAcme")

    problems = build.ats_problems(ATS_RESUME, text, text, FONTS_OK)

    assert problems == ["the role 'Developer — Acme' is not in the PDF text as one line"]


def test_ats_non_standard_or_unreadable_headings_fail():
    md = ATS_RESUME.replace("## Education", "## My Journey")
    text = ATS_TEXT.replace("KEY SKILLS", "K E Y  S K I L L S").replace("EDUCATION", "MY JOURNEY")

    problems = build.ats_problems(md, text, text, FONTS_OK)

    assert len(problems) == 2
    assert "section heading 'Key Skills' does not come out of the PDF as one line" in problems
    assert problems[1].startswith("section heading 'My Journey' is not one an ATS recognises")


def test_ats_key_skills_out_of_order_fail():
    text = ATS_TEXT.replace("Python · Infrastructure as\nCode · Go", "Python\nGo\nInfrastructure as Code")

    assert build.ats_problems(ATS_RESUME, text, text, FONTS_OK) == [
        "Key Skills come out of the PDF out of order, from 'Go' on"
    ]


def test_ats_merged_letters_fail():
    text = ATS_TEXT.replace("Built it.", "Built the ﬁnance ﬂow.")

    assert build.ats_problems(ATS_RESUME, text, text, FONTS_OK) == [
        "merged-letter or unreadable characters in the PDF text: 'ﬁnance', 'ﬂow.'"
    ]


def test_ats_word_split_at_a_hyphen_fails():
    layout = ATS_TEXT + "• Owned the full-\n  platform deployment and the end-to-end tests.\n"

    assert build.ats_problems(ATS_RESUME, ATS_TEXT, layout, FONTS_OK) == [
        "full-platform is split across two lines at its hyphen"
    ]


def test_ats_unembedded_font_fails():
    fonts = FONTS_OK + (
        "Helvetica                            Type 1            Custom           no  no  no       12  0\n"
    )

    assert build.ats_problems(ATS_RESUME, ATS_TEXT, ATS_TEXT, fonts) == [
        "font not embedded: Helvetica"
    ]


def test_ats_letter_skips_the_resume_only_checks():
    text = "Dear Sam,\nA letter with no headings.\n"

    assert build.ats_problems("Dear Sam,\n\n## Odd heading\n", text, text, FONTS_OK, letter=True) == []


def test_cli_ats_failure_publishes_no_pdf(tmp_path):
    workspace, folder = cli_workspace(tmp_path)
    (folder / "resume.md").write_text(
        CHECK_RESUME.replace("## Professional Summary", "## About Me")
    )

    result = run_cli(tmp_path, workspace, folder)

    assert result.returncode != 0
    assert "resume.md fails the ATS check" in result.stderr
    assert "section heading 'About Me' is not one an ATS recognises" in result.stderr
    assert not (folder / "out").exists()
