"""Release packaging checks: Plugin manifest, staging script, Linux desktop assets and PKGBUILD,
and the Release notes gate."""

import hashlib
import os
import re
import shlex
import shutil
import subprocess
import textwrap

import pytest

from conftest import ROOT

# Tracked under plugin/ but not part of an installed Plugin.
NOT_SHIPPED = ("plugin/tests/",)


def archive_patterns():
    """The ``plugin/`` globs of packaging/plugin-files.txt, as regexes."""
    manifest = (ROOT / "packaging" / "plugin-files.txt").read_text()
    globs = [
        line.strip()
        for line in manifest.splitlines()
        if line.strip() and not line.lstrip().startswith("#")
    ]
    return [
        re.compile(
            re.escape(glob).replace(r"\*\*", ".*").replace(r"\*", "[^/]*") + "$"
        )
        for glob in globs
    ]


def tracked_shipped_plugin_files():
    """Tracked plugin/ paths that every release archive and OS package must include."""
    tracked = subprocess.run(
        ["git", "ls-files", "plugin"], cwd=ROOT, capture_output=True, text=True, check=True
    ).stdout.splitlines()
    return sorted(path for path in tracked if not path.startswith(NOT_SHIPPED))


def test_release_archive_ships_every_plugin_file():
    patterns = archive_patterns()
    missing = [
        path
        for path in tracked_shipped_plugin_files()
        if not any(p.match(path) for p in patterns)
    ]
    assert patterns and not missing, f"packaging/plugin-files.txt leaves out: {missing}"


def test_stage_plugin_copies_every_tracked_plugin_file(tmp_path):
    subprocess.run(
        [str(ROOT / "scripts" / "stage-plugin.sh"), str(tmp_path)],
        cwd=ROOT,
        check=True,
    )
    staged = sorted(
        path.relative_to(tmp_path).as_posix()
        for path in tmp_path.rglob("*")
        if path.is_file()
    )
    assert staged == tracked_shipped_plugin_files()


def test_linux_desktop_entry_matches_wayland_app_id():
    window_go = (ROOT / "internal" / "desktop" / "window" / "window.go").read_text()
    match = re.search(r'AppID\s*=\s*"([^"]+)"', window_go)
    assert match, "AppID constant not found in internal/desktop/window/window.go"
    app_id = match.group(1)

    desktop_file = ROOT / "packaging" / "linux" / f"{app_id}.desktop"
    icon_file = ROOT / "packaging" / "linux" / f"{app_id}.svg"
    assert desktop_file.is_file(), f"missing {desktop_file}"
    assert icon_file.is_file(), f"missing {icon_file}"

    entries = {}
    for line in desktop_file.read_text().splitlines():
        if "=" in line and not line.lstrip().startswith("#"):
            key, value = line.split("=", 1)
            entries[key.strip()] = value.strip()

    assert entries.get("Type") == "Application"
    assert entries.get("Name") == "Rolecall"
    assert entries.get("Exec") == "rolecall"
    assert entries.get("Icon") == app_id
    assert entries.get("StartupWMClass") == app_id
    assert entries.get("Terminal") == "false"

    source_icon = (ROOT / "internal" / "desktop" / "screens" / "static" / "icon.svg").read_bytes()
    assert icon_file.read_bytes() == source_icon


def test_arch_pkgbuild_declares_native_linux_packaging():
    pkgbuild = (ROOT / "packaging" / "arch" / "PKGBUILD").read_text()

    def array(name):
        match = re.search(rf"^{name}=\(([^)]*)\)", pkgbuild, re.MULTILINE)
        assert match, f"missing PKGBUILD array {name}"
        return set(shlex.split(match.group(1)))

    assert array("arch") == {"aarch64", "x86_64"}
    assert array("makedepends") == {"go", "nodejs", "npm"}
    assert array("depends") == {
        "alsa-lib", "libcups", "gtk3", "libxcomposite", "libxdamage",
        "libxrandr", "mesa", "nss", "xdg-utils",
    }
    assert "dev.rolecall.Rolecall.desktop" in pkgbuild
    assert "dev.rolecall.Rolecall.svg" in pkgbuild
    assert "stage-plugin.sh" in pkgbuild


NOTES_DIR = "internal/desktop/screens/releasenotes"


def release_notes_repo(root, notes):
    """A throwaway copy of the Release notes check beside the given notes files."""
    (root / "scripts").mkdir()
    shutil.copy(ROOT / "scripts" / "check-release-notes.sh", root / "scripts")
    (root / NOTES_DIR).mkdir(parents=True)
    for version, text in notes.items():
        (root / NOTES_DIR / f"{version}.md").write_bytes(text.encode())
    return root


def check_release_notes(root, tag):
    return subprocess.run(
        ["sh", str(root / "scripts" / "check-release-notes.sh"), tag],
        cwd=root,
        capture_output=True,
        text=True,
    )


@pytest.mark.parametrize("tag", ["v1.2.3", "v1.2.3-rc.1"])
def test_release_notes_check_prints_the_notes_of_the_version(tmp_path, tag):
    root = release_notes_repo(
        tmp_path, {"1.2.3": "**Security update**\n\n- The **Drafts** screen is faster.\n"}
    )
    result = check_release_notes(root, tag)
    assert result.returncode == 0, result.stderr
    assert result.stdout.strip().endswith(f"{NOTES_DIR}/1.2.3.md")


@pytest.mark.parametrize(
    "notes, reason",
    [
        ({}, "missing"),
        ({"1.2.2": "Old notes.\n"}, "missing"),
        ({"1.2.3": " \n\n"}, "missing"),
        ({"1.2.3": "**Draft**\n\nNew things.\n"}, "draft"),
        ({"1.2.3": "New things.\r\n  **draft**  \r\n"}, "draft"),
    ],
)
def test_release_notes_check_stops_a_release(tmp_path, notes, reason):
    result = check_release_notes(release_notes_repo(tmp_path, notes), "v1.2.3")
    assert result.returncode != 0
    assert reason in result.stderr
    assert not result.stdout


def release_step_script(name):
    """The shell script of a named ``run: |`` step of release.yml."""
    workflow = (ROOT / ".github" / "workflows" / "release.yml").read_text()
    step = workflow.split(f"- name: {name}\n", 1)[1]
    block = step.split("run: |\n", 1)[1]
    lines = []
    for line in block.splitlines():
        if line.strip() and not line.startswith(" " * 10):
            break
        lines.append(line)
    return textwrap.dedent("\n".join(lines))


@pytest.mark.parametrize(
    "tag, notes, published",
    [
        ("v1.2.3", "**Security update**\n\nFixes a flaw.\n", True),
        ("v1.2.3-rc.1", "A preview.\n", True),
        ("v1.2.3", "**Draft**\n\nNot approved.\n", False),
    ],
)
def test_publish_step_uses_the_notes_file_as_the_release_text(tmp_path, tag, notes, published):
    """Runs the real publish step against a fake ``gh``, which records what it is given."""
    root = release_notes_repo(tmp_path, {"1.2.3": notes})
    (root / "dist").mkdir()
    (root / "dist" / "checksums.txt").write_text("fictional\n")
    fake = root / "bin" / "gh"
    fake.parent.mkdir()
    fake.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > gh-args\n')
    fake.chmod(0o755)

    result = subprocess.run(
        ["bash", "-c", release_step_script("Publish GitHub Release")],
        cwd=root,
        env={**os.environ, "PATH": f"{fake.parent}{os.pathsep}{os.environ['PATH']}", "TAG": tag, "REPO": "example/repo"},
        capture_output=True,
        text=True,
    )

    if not published:
        assert result.returncode != 0
        assert not (root / "gh-args").exists()
        return
    assert result.returncode == 0, result.stderr
    args = (root / "gh-args").read_text().splitlines()
    assert args[:3] == ["release", "create", tag]
    assert "--generate-notes" not in args
    notes_file = root / args[args.index("--notes-file") + 1]
    assert notes_file.read_text() == notes
    assert ("--prerelease" in args) == ("-" in tag)


def test_release_stops_before_building_when_notes_are_missing():
    workflow = (ROOT / ".github" / "workflows" / "release.yml").read_text()
    tag_job = workflow.split("\n  tag:\n", 1)[1].split("\n  ci:\n", 1)[0]
    assert 'scripts/check-release-notes.sh "$TAG"' in tag_job


def release_jobs():
    """The text of each job of release.yml, without its comments, by name."""
    workflow = (ROOT / ".github" / "workflows" / "release.yml").read_text()
    lines = [line for line in workflow.split("\njobs:\n", 1)[1].splitlines() if not line.lstrip().startswith("#")]
    parts = re.split(r"(?m)^  ([\w-]+):$", "\n".join(lines))
    return dict(zip(parts[1::2], parts[2::2]))


def test_only_the_approved_signing_job_reads_the_release_key():
    jobs = release_jobs()
    assert [name for name, job in jobs.items() if "secrets.ROLECALL_UPDATE_SIGNING_KEY" in job] == ["sign-update"]
    signing = jobs["sign-update"]
    assert "    environment: release\n" in signing
    assert "if: github.event_name == 'push' && startsWith(github.ref, 'refs/tags/v')" in signing
    assert "write" not in signing
    assert signing.index("go build") < signing.index("secrets.ROLECALL_UPDATE_SIGNING_KEY")
    # It sees the checksums, never a package.
    assert re.findall(r"download-artifact@.*\n\s+with:\n\s+(.+)", signing) == ["name: update-checksums"]
    assert "environment:" not in jobs["sign-update-dry-run"] and "secrets." not in jobs["sign-update-dry-run"]
    for name in ("sign-update", "sign-update-dry-run", "release"):
        assert jobs[name].count("setup-go@") == jobs[name].count("cache: false") == 1


def test_nothing_is_published_before_the_app_would_trust_it():
    jobs = release_jobs()
    publishing = jobs["release"]
    assert "needs: [release-inputs, sign-update]" in publishing
    assert "continue-on-error" not in "".join(jobs.values())
    # A step's own `if:` could skip the check, or publish after it failed.
    assert re.findall(r"""["']?\bif["']?\s*:.*""", publishing) == ["if: github.event_name == 'push'"]
    check = publishing.index("- name: Check the release as the app does")
    assert check < publishing.index("cosign-installer@") < publishing.index("attest-build-provenance@")
    assert check < publishing.index("gh release create")


def release_archives():
    """What the packaging scripts say they make."""
    names = set()
    for script in ("package-linux.sh", "package-macos.sh"):
        for name in re.findall(r"^#   - (\S+)", (ROOT / "scripts" / script).read_text(), re.M):
            archs = ("amd64", "arm64") if "<arch>" in name else ("",)
            names.update(name.replace("<arch>", arch) for arch in archs)
    return names


@pytest.fixture
def release_files(tmp_path):
    """A repository with a whole, signed release in dist/ and a fake ``go`` that accepts it."""
    (tmp_path / "scripts").mkdir()
    shutil.copy(ROOT / "scripts" / "check-release-files.sh", tmp_path / "scripts")
    dist = tmp_path / "dist"
    dist.mkdir()
    lines = []
    for name in sorted(n + end for n in release_archives() for end in ("", ".sbom.json")):
        (dist / name).write_text(f"fictional {name}\n")
        lines.append(f"{hashlib.sha256((dist / name).read_bytes()).hexdigest()}  {name}\n")
    (dist / "checksums.txt").write_text("".join(lines))
    (dist / "checksums.txt.sig").write_text("fictional\n")
    fake_go(tmp_path, 0)
    return tmp_path


def fake_go(root, code):
    (root / "bin").mkdir(exist_ok=True)
    go = root / "bin" / "go"
    go.write_text(f'#!/bin/sh\nprintf "%s\\n" "$@" > go-args\nexit {code}\n')
    go.chmod(0o755)


def run_release_check(root):
    """Runs the publishing job's real check step."""
    return subprocess.run(
        ["bash", "-c", release_step_script("Check the release as the app does")],
        cwd=root,
        env={**os.environ, "PATH": f"{root / 'bin'}{os.pathsep}{os.environ['PATH']}", "TAG": "v1.2.3"},
        capture_output=True,
        text=True,
    )


def test_a_whole_signed_release_passes_the_check(release_files):
    result = run_release_check(release_files)
    assert result.returncode == 0, result.stderr
    assert (release_files / "go-args").read_text().split() == [
        "run", "./cmd/rolecall-update-signer", "verify", "v1.2.3", "dist/checksums.txt", "dist/checksums.txt.sig",
    ]


def test_an_untrusted_signature_stops_the_release(release_files):
    fake_go(release_files, 1)
    assert run_release_check(release_files).returncode != 0


ARCHIVE = "rolecall_linux_amd64.tar.gz"


@pytest.mark.parametrize("fault", ["unlisted", "folder", "missing", "changed", "listed only", "archive not made", "symlink", "hard link"])
def test_files_that_are_not_the_signed_release_stop_it(release_files, fault):
    dist = release_files / "dist"
    checksums = dist / "checksums.txt"
    if fault == "unlisted":
        (dist / "rolecall_linux_riscv64.tar.gz").write_text("not signed\n")
    elif fault == "folder":
        (dist / "more").mkdir()
    elif fault == "missing":
        (dist / ARCHIVE).unlink()
    elif fault in ("symlink", "hard link"):
        outside = release_files / "outside"
        (dist / ARCHIVE).rename(outside)
        (dist / ARCHIVE).symlink_to(outside) if fault == "symlink" else os.link(outside, dist / ARCHIVE)
    elif fault == "changed":
        (dist / ARCHIVE).write_text("changed\n")
    elif fault == "listed only":
        checksums.write_text(checksums.read_text() + "0" * 64 + "  extra.tar.gz\n")
    else:
        (dist / ARCHIVE).unlink()
        kept = [line for line in checksums.read_text().splitlines(True) if not line.endswith(f"  {ARCHIVE}\n")]
        checksums.write_text("".join(kept))
    assert run_release_check(release_files).returncode != 0
