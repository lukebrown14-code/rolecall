"""The Profile guide drafts a Profile in the shape the Go reader consumes."""

from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SKILL = ROOT / "plugin" / "skills" / "rolecall" / "references" / "create-profile.md"
WORKSPACE = ROOT / "fixtures" / "workspace"


def test_skill_documents_resume_and_questionnaire_paths_and_final_approval():
    text = SKILL.read_text()

    assert "From a resume" in text
    assert "From scratch" in text
    assert "`read_cv`" in text
    assert "Owner to save the approved sections" in text
    assert "approve" in text.lower()


def test_documented_profile_shape_has_the_sections_the_go_reader_needs():
    text = (WORKSPACE / "profile" / "master-profile.md").read_text()

    assert "## Contact" in text
    assert "| Name | Alex Quinn |" in text
    assert "| Email | alex.quinn@example.test |" in text
    assert "## Experience" in text
    assert "### Acme — Brisbane, AU" in text
    assert "**Dates:** 2023 – Ongoing" in text
    assert "**Canonical title:** Developer" in text
    assert "Built services in Python" in text
    assert "Lifted unit coverage" in text
    assert "## Key Skills" in text
