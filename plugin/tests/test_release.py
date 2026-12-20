"""Release packaging checks: Plugin manifest, staging script, Linux desktop assets and PKGBUILD."""

import re
import subprocess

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
    assert "arch=('aarch64' 'x86_64')" in pkgbuild
    assert "depends=('gtk4' 'webkitgtk-6.0')" in pkgbuild
    assert "dev.rolecall.Rolecall.desktop" in pkgbuild
    assert "dev.rolecall.Rolecall.svg" in pkgbuild
    assert "stage-plugin.sh" in pkgbuild
