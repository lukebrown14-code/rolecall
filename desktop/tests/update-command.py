"""Run the update command that an installed Rolecall shows, and check that nothing is lost.

Usage, as root on a disposable Debian, Ubuntu or Arch machine: update-command.py OLD NEW

OLD and NEW are packages for this machine. NEW is a finished version, such as 1.0.0. The test
serves NEW as a release from this machine, so nothing is published or downloaded. The app, curl
and install.sh run as they ship: they reach the stand-in for GitHub through the usual proxy and
certificate settings, which only this test's own account has. Cosign is a stand-in too, because
only GitHub can sign a release. The password prompt, apt and pacman are real.

One check does use the internet: install.sh downloads the real Cosign, about 60 MB, and uses it on
Rolecall v0.12.0.

A container needs the capabilities SYS_ADMIN, to mount a small disk, and SYS_PTRACE, so that root
sees every account's programs. The test removes only what it made. It does not start if Rolecall
or its account is already there.
"""
import contextlib
import fcntl
import hashlib
import html
import http.cookiejar
import http.server
import io
import json
import os
import pty
import pwd
import re
import select
import shutil
import signal
import sqlite3
import ssl
import stat
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.parse
import urllib.request
from pathlib import Path

REPO = "lukebrown14-code/rolecall"
OWNER = "rolecall-owner"
PASSWORD = "fictional-password"
SOURCE = Path(__file__).resolve().parents[2]
SUDOERS = Path("/etc/sudoers.d/rolecall-update-test")
PROMPT = re.compile(rb"password[^\n]*: ?$", re.IGNORECASE)
# pacman shows the cursor after a question.
PROCEED = re.compile(rb"Proceed with installation\? \[Y/n\] (\x1b\[\?25h)?$")
SKIP = re.compile(rb"skip the above package for this upgrade\? \[y/N\] (\x1b\[\?25h)?$")
CTRL_C = b"\x03"

# A fictional 0.x install. A copy of the new package lists these files as a release, because the
# list that ships holds real releases only.
OLD_INSTALL = {
    "rolecall": '#!/bin/sh\necho "old fictional Rolecall"\n',
    "plugin/README.md": "The old fictional Plugin.\n",
    "dev.rolecall.Rolecall.desktop": "[Desktop Entry]\nType=Application\nName=Rolecall\nExec=rolecall\n",
    "dev.rolecall.Rolecall.svg": "<svg/>\n",
}
OLD_LIST = "".join(f"{hashlib.sha256(content.encode()).hexdigest()}  v0.0.1/{name}\n" for name, content in OLD_INSTALL.items())

COSIGN = """#!/bin/sh
# Stands in for a real signature: the bundle names who signed and what.
[ "$1" != version ] || exit 0
[ "$1 $3 $5" = "verify-blob --bundle --certificate-identity" ] || exit 2
[ "$(cat "$4")" = "$6 $(sha256sum < "$2")" ] || { echo "no matching signature" >&2; exit 1; }
"""


# The real functions of install.sh, on a published release. It has no system package, so this checks
# the archive of that release. The same signature must not pass for another version.
REAL_CHECK = """
tmp=$(mktemp -d)
trap cleanup EXIT
arch=%s version=v0.12.0
archive="rolecall_linux_$arch.tar.gz"
base="https://github.com/$repo/releases/download/$version"
download "$base/checksums.txt" "$tmp/checksums.txt"
verify_linux_package
if (version=v0.11.2; verify_signature "$fetched_cosign"); then exit 1; fi
"""


def main_file(system):
    return system.program.parent / "resources/app/main.js"


def run(*command, **options):
    return subprocess.run(command, check=True, text=True, stdout=subprocess.PIPE, **options).stdout


class Deb:
    name, file, program = "deb", "deb", Path("/opt/rolecall/rolecall")

    def version(self, package):
        return run("dpkg-deb", "-f", package, "Version").strip().replace("~", "-")

    def install(self, package):
        run("apt-get", "install", "-y", "--allow-downgrades", package)

    def exists(self):
        # dpkg can list a package that it once knew and no longer has.
        query = subprocess.run(["dpkg-query", "-W", "-f=${db:Status-Status}", "rolecall"], capture_output=True, text=True)
        return query.stdout not in ("", "not-installed")

    def state(self):
        return run("dpkg-query", "-W", "-f=${Status} ${Version}", "rolecall") + run("dpkg", "--audit")

    def recorded(self, version):
        return version.replace("-", "~")

    def working(self, version):
        return f"install ok installed {self.recorded(version)}"

    def remove(self):
        if self.exists():
            run("dpkg", "--purge", "rolecall")

    def fill_the_disk(self, _):
        """dpkg undoes an install that does not fit."""

    def damages(self):
        """Ways to break the installed copy that the package manager alone does not always notice."""
        yield "a changed file", lambda: main_file(self).write_text("fictional damage")
        desktop = self.program.parent / "rolecall-desktop"
        yield "a desktop program that cannot start", lambda: desktop.chmod(0o644)

        def cut_the_list():
            sums = Path("/var/lib/dpkg/info/rolecall.md5sums")
            sums.write_text("".join(line for line in sums.read_text().splitlines(True) if "/rolecall-desktop" not in line))
            os.truncate(desktop, 0)
        yield "an empty desktop program that the list leaves out", cut_the_list

        def forget():
            Path("/var/lib/dpkg/info/rolecall.md5sums").unlink()
            main_file(self).write_text("fictional damage")
        yield "a changed file and no list to check it with", forget

    def newer_revision(self, package, scratch):
        def change(root):
            control = root / "DEBIAN/control"
            control.write_text(re.sub(r"(?m)^(Version: .*)$", r"\1-1", control.read_text()))
        return self.changed(package, scratch, change)

    def with_old_list(self, package, scratch):
        def change(root):
            listed = root / "opt/rolecall/old-install-files.txt"
            listed.write_text(listed.read_text() + OLD_LIST)
        # The package has no list of checksums of its own: dpkg makes one as it unpacks.
        return self.changed(package, scratch, change)

    def changed(self, package, scratch, change):
        root, changed = scratch / "variant", scratch / "variant.deb"
        run("dpkg-deb", "-R", package, root)
        change(root)
        run("dpkg-deb", "-Znone", "-b", root, changed)
        shutil.rmtree(root)
        return changed

    @contextlib.contextmanager
    def locked(self):
        with open("/var/lib/dpkg/lock-frontend", "w") as lock:
            fcntl.lockf(lock, fcntl.LOCK_EX)
            yield

    def variants(self, package, scratch):
        """Packages with the right name and version that this system cannot install, and the
        answers to what the package manager then asks."""
        def missing(root):
            control = root / "DEBIAN/control"
            control.write_text(control.read_text().replace("Depends: ", "Depends: rolecall-test-missing, "))

        def stops(root):
            script = root / "DEBIAN/preinst"
            script.write_text("#!/bin/sh\necho 'fictional failure' >&2\nexit 1\n")
            script.chmod(0o755)

        for name, change in (("needs a newer system", missing), ("fails while installing", stops)):
            yield name, self.changed(package, scratch, change), []


class Arch:
    name, file, program = "arch", "pkg.tar.zst", Path("/usr/lib/rolecall/rolecall")

    def version(self, package):
        version = run("pacman", "-Qp", package).split()[1].rsplit("-", 1)[0]
        return re.sub(r"^([0-9.]+)([a-z])", r"\1-\2", version)

    def install(self, package):
        run("pacman", "-U", "--noconfirm", package)

    def state(self):
        return run("pacman", "-Q", "rolecall").strip() + run("pacman", "-Qkq", "rolecall")

    def exists(self):
        return subprocess.run(["pacman", "-Q", "rolecall"], capture_output=True).returncode == 0

    def recorded(self, version):
        return version.replace("-", "", 1) + "-1"

    def working(self, version):
        return f"rolecall {self.recorded(version)}"

    def remove(self):
        if self.exists():
            run("pacman", "-R", "--noconfirm", "rolecall")

    def fill_the_disk(self, cleanup):
        """pacman looks for space first, but another program can use it up after that."""
        settings = Path("/etc/pacman.conf")
        before = settings.read_text()
        cleanup.callback(settings.write_text, before)
        settings.write_text(re.sub(r"(?m)^CheckSpace", "#CheckSpace", before))

    def stop_partway(self, package):
        """Leave what a power cut leaves: some files, and a record that pacman cannot read."""
        install = subprocess.Popen(["pacman", "-U", "--noconfirm", package], stdout=subprocess.DEVNULL)
        records = Path("/var/lib/pacman/local")
        while not any(not (record.parent / "desc").exists() for record in records.glob("rolecall-*/mtree")):
            assert install.poll() is None, "pacman finished before it could be stopped"
        time.sleep(0.05)
        install.kill()
        install.wait()
        Path("/var/lib/pacman/db.lck").unlink()

    def damages(self):
        """Ways to break the installed copy that the package manager alone does not always notice."""
        yield "a changed file", lambda: main_file(self).write_text("fictional damage")

        def forget():
            Path("/var/lib/pacman/local", self.state().replace(" ", "-"), "mtree").unlink()
            main_file(self).write_text("fictional damage")
        yield "a changed file and no list to check it with", forget

    def newer_revision(self, package, scratch):
        return self.changed(package, scratch, lambda info: re.sub(r"(?m)^(pkgver = .*)-1$", r"\1-2", info))

    def with_old_list(self, package, scratch):
        root, changed = scratch / "variant", scratch / "variant.pkg.tar"
        root.mkdir()
        run("bsdtar", "-xpf", package, "-C", root)
        listed = root / "usr/lib/rolecall/old-install-files.txt"
        listed.write_text(listed.read_text() + OLD_LIST)
        names = sorted(name for name in os.listdir(root) if name != ".MTREE")
        # As makepkg writes it, so that pacman can check every file.
        run("bsdtar", "-czf", ".MTREE", "--format=mtree",
            "--options=!all,use-set,type,uid,gid,mode,time,size,md5,sha256,link", *names, cwd=root)
        run("bsdtar", "-cf", changed, "-C", root, ".MTREE", *names)
        shutil.rmtree(root)
        return changed

    def changed(self, package, scratch, change):
        root, changed = scratch / "variant", scratch / "variant.pkg.tar"
        root.mkdir()
        run("bsdtar", "-xpf", package, "-C", root)
        info = root / ".PKGINFO"
        info.write_text(change(info.read_text()))
        run("bsdtar", "-cf", changed, "-C", root, *sorted(os.listdir(root)))
        shutil.rmtree(root)
        return changed

    @contextlib.contextmanager
    def locked(self):
        lock = Path("/var/lib/pacman/db.lck")
        lock.touch(exist_ok=False)
        try:
            yield
        finally:
            lock.unlink()

    def variants(self, package, scratch):
        changed = self.changed(package, scratch, lambda info: info + "depend = rolecall-test-missing\n")
        yield "needs a newer system", changed, [(SKIP, b"y\n")]


class GitHub:
    """Answers for GitHub's addresses through a proxy on this machine."""

    def __init__(self, scratch):
        # meanwhile is what happens on this machine while the signature downloads.
        # cut is a file that arrives without its last bytes: as many as missing, or else half of it.
        self.online, self.files, self.cut, self.missing, self.meanwhile = True, {}, None, 0, None
        self.script = (SOURCE / "scripts/install.sh").read_bytes()
        key, self.certificate = scratch / "key.pem", scratch / "certificate.pem"
        hosts = ("api.github.com", "github.com", "raw.githubusercontent.com")
        run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=Rolecall test",
            "-addext", "subjectAltName=" + ",".join("DNS:" + h for h in hosts),
            "-keyout", key, "-out", self.certificate, stderr=subprocess.DEVNULL)
        self.certificate.chmod(0o644)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(self.certificate, key)
        github = self

        class Proxy(http.server.BaseHTTPRequestHandler):
            protocol_version, host = "HTTP/1.1", ""

            def log_message(self, *_):
                pass

            def do_CONNECT(self):
                if not github.online:
                    self.send_error(502)
                    return
                self.send_response(200)
                self.end_headers()
                self.host = self.path.removesuffix(":443")
                with tls.wrap_socket(self.connection, server_side=True) as self.connection:
                    self.rfile = self.connection.makefile("rb")
                    self.wfile = self.connection.makefile("wb")
                    with contextlib.suppress(BrokenPipeError, ConnectionResetError, ssl.SSLError):
                        self.handle_one_request()
                        self.wfile.flush()
                self.close_connection = True

            def do_GET(self):
                address = "https://" + self.host + self.path
                if github.meanwhile and address.endswith(".sigstore.json"):
                    github.meanwhile()
                body = github.files.get(address)
                self.send_response(404 if body is None else 200)
                body = b"" if body is None else body if isinstance(body, bytes) else body.read_bytes()
                self.send_header("Content-Length", str(len(body)))
                self.send_header("Connection", "close")
                self.end_headers()
                if github.cut and address.endswith(github.cut):
                    body = body[:-github.missing or len(body) // 2]
                self.wfile.write(body)

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Proxy)
        self.server.daemon_threads = True
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def offer_cosign(self, machine):
        """Serve the stand-in as the Cosign that install.sh downloads. Return a copy of install.sh
        that expects it, as the real one must refuse it."""
        program, file = COSIGN.encode(), io.BytesIO()
        with tarfile.open(fileobj=file, mode="w:gz") as archive:
            # A real one is large, so make this one too big for a very small disk.
            for name, content in ((f"usr/bin/cosign-linux-{machine}", program), ("padding", os.urandom(1 << 20))):
                entry = tarfile.TarInfo(name)
                entry.size, entry.mode = len(content), 0o755
                archive.addfile(entry, io.BytesIO(content))
        script = self.script.decode()
        version = re.search(r"(?m)^  cosign_version=(\S+)$", script)[1]
        built_for = {"amd64": "x86_64", "arm64": "aarch64"}[machine]
        self.files[f"https://github.com/sigstore/cosign/releases/download/v{version}/cosign_{version}_{built_for}.apk"] = file.getvalue()
        script, sums = re.subn(r"(?m)^(      cosign_sum=)[0-9a-f]{64}$", r"\g<1>" + hashlib.sha256(file.getvalue()).hexdigest(), script)
        assert sums == 2, "install.sh must hold one checksum of Cosign for each processor"
        return script.encode()

    def release(self, tag, name, package, signed_as=None):
        """Publish package under tag, as scripts and release.yml would."""
        base = f"https://github.com/{REPO}/releases/download/{tag}/"
        sums = f"{hashlib.sha256(package.read_bytes()).hexdigest()}  {name}\n".encode()
        signer = f"https://github.com/{REPO}/.github/workflows/release.yml@refs/tags/{signed_as or tag}"
        self.files |= {
            f"https://api.github.com/repos/{REPO}/releases?per_page=100": json.dumps(
                [{"tag_name": tag, "body": f"Fictional notes for {tag}"}]).encode(),
            f"https://raw.githubusercontent.com/{REPO}/{tag}/scripts/install.sh": self.script,
            base + name: package,
            base + "checksums.txt": sums,
            base + "checksums.txt.sigstore.json": f"{signer} {hashlib.sha256(sums).hexdigest()}  -\n".encode(),
        }
        return base


def add_workspace(home, account):
    """Give account a home folder with fictional records."""
    workspace = home / ".rolecall/workspace"
    workspace.parent.mkdir(parents=True)
    shutil.copytree(SOURCE / "fixtures/old-releases/v0.12-full", workspace, symlinks=True)
    (home / ".config/rolecall").mkdir(parents=True)
    (home / ".config/rolecall/config.toml").write_text(f'workspace = "{workspace}"\ntheme = "dark"\n')
    run("chown", "-R", f"{account}:", home)
    return workspace


class Owner:
    """A new account with fictional records, whose sudo asks for a password."""

    def __init__(self, scratch, github, cleanup):
        run("useradd", "--create-home", "--shell", "/bin/bash", OWNER)
        cleanup.callback(subprocess.run, ["userdel", "--remove", OWNER], stderr=subprocess.DEVNULL)
        run("chpasswd", input=f"{OWNER}:{PASSWORD}\n")
        cleanup.callback(SUDOERS.unlink, missing_ok=True)
        SUDOERS.write_text(f"{OWNER} ALL=(ALL:ALL) ALL\n")
        SUDOERS.chmod(0o440)
        self.account = pwd.getpwnam(OWNER)
        self.home = Path(self.account.pw_dir)
        self.workspace = add_workspace(self.home, OWNER)

        stand_ins, no_curl, no_cosign = scratch / "bin", scratch / "no-curl", scratch / "no-cosign"
        stand_ins.mkdir()
        (stand_ins / "cosign").write_text(COSIGN)
        (stand_ins / "cosign").chmod(0o755)
        for folder, left_out in (no_curl, "curl"), (no_cosign, "cosign"):
            folder.mkdir()
            for program in Path("/usr/bin").iterdir():
                if program.name != left_out:
                    (folder / program.name).symlink_to(program)
        proxy = f"http://127.0.0.1:{github.server.server_port}"
        self.env = {
            "HOME": str(self.home), "USER": OWNER, "LOGNAME": OWNER, "LANG": "C.UTF-8", "TERM": "dumb",
            "PATH": f"{stand_ins}:/usr/bin:/bin",
            "HTTPS_PROXY": proxy, "https_proxy": proxy,
            "SSL_CERT_FILE": str(github.certificate), "CURL_CA_BUNDLE": str(github.certificate),
            "WGETRC": str(scratch / "wgetrc"),
        }
        (scratch / "wgetrc").write_text(f"ca_certificate = {github.certificate}\n")
        self.without_curl = {"PATH": f"{stand_ins}:{no_curl}"}
        self.without_cosign = {"PATH": str(no_cosign)}

    def become(self):
        os.initgroups(OWNER, self.account.pw_gid)
        os.setgid(self.account.pw_gid)
        os.setuid(self.account.pw_uid)
        os.chdir(self.home)

    def start(self, *command, env=(), **options):
        return subprocess.Popen(command, env=self.env | dict(env), preexec_fn=self.become, text=True, **options)

    def export(self):
        with self.start("/usr/bin/rolecall", "export", "--format", "json", stdout=subprocess.PIPE) as export:
            records = json.load(export.stdout)
        assert export.returncode == 0 and records, "Rolecall could not read its records"
        return records

    def paste(self, command, answers=(), env=()):
        """Run command in a terminal. Each answer is a prompt to wait for, and what to
        type or a function that returns it."""
        answers, output, seen, unexpected = list(answers), b"", 0, False
        pid, terminal = pty.fork()
        if pid == 0:
            self.become()
            os.execve("/bin/bash", ["bash", "-c", command], self.env | dict(env))
        deadline = time.monotonic() + 90
        while True:
            assert time.monotonic() < deadline, f"the command did not finish:\n{output.decode(errors='replace')}"
            if not select.select([terminal], [], [], 1)[0]:
                continue
            try:
                read = os.read(terminal, 65536)
            except OSError:  # Linux ends a terminal this way
                break
            if not read:
                break
            output += read
            if answers and answers[0][0].search(output[seen:]):
                seen = len(output)
                time.sleep(0.3)  # sudo discards what was typed before it turned echo off
                answer = answers.pop(0)[1]
                os.write(terminal, answer() if callable(answer) else answer)
            elif not answers and (PROMPT.search(output[seen:]) or PROCEED.search(output[seen:])):
                os.write(terminal, CTRL_C)
                unexpected = True
        status = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
        os.close(terminal)
        text = output.decode(errors="replace").replace("\r\n", "\n")
        assert not answers, f"never asked {answers}:\n{text}"
        assert not unexpected, f"asked for more than expected:\n{text}"
        assert PASSWORD not in text, "the terminal showed the password"
        return status, text


def update_card(owner, tag, env=()):
    """Open the installed app in Browser mode, check for updates and read the card."""
    app = owner.start("/usr/bin/rolecall", "--browser", "--no-open", env=env, stdin=subprocess.DEVNULL,
                      stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        link = re.search(r"http://127\.0\.0\.1:\S+", app.stdout.readline() or app.stderr.read())[0]
        browser = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

        def get(address, data=None, headers=()):
            request = urllib.request.Request(address, data, dict(headers))
            with browser.open(request, timeout=30) as answer:
                return answer.read().decode()

        origin, base = re.match(r"(http://[^/]+)(/[^/]+)", link).groups()
        get(link)  # signs in
        token = re.search(r'data-post-token="([^"]+)"', get(f"{origin}{base}/today"))[1]
        get(f"{origin}{base}/settings/updates/check", b"", {"X-Rolecall-Token": token, "Origin": origin})
        page, card = get(f"{origin}{base}/today"), get(f"{origin}{base}/updates/card?version={urllib.parse.quote(tag)}")
    finally:
        app.send_signal(signal.SIGINT)
        app.communicate(timeout=30)
    assert f"Fictional notes for {tag}" in card, card
    for step in ("Save a backup", "Close Rolecall", "Close any AI client", "administrator password"):
        assert step in card, f"the card does not say {step!r}"
    assert "Install and restart" not in page + card
    shown = re.findall(r"<code>(.*?)</code>", card, re.DOTALL)
    assert len(shown) == 1, shown
    return html.unescape(shown[0])


def tree(folder):
    """Every path under folder with its owner, permissions and content."""
    found = {}
    for path in sorted(folder.rglob("*")):
        info = path.lstat()
        content = None
        if stat.S_ISLNK(info.st_mode):
            content = os.readlink(path)
        elif stat.S_ISREG(info.st_mode):
            content = hashlib.sha256(path.read_bytes()).hexdigest()
        found[str(path)] = (info.st_uid, info.st_gid, info.st_mode, content)
    return found


def put_old_install(owner):
    """Put the fictional 0.x install in the home folder, with a file of the Owner's among it.
    Return what an update must remove, and that file."""
    share = owner.home / ".local/share"
    program, command = share / "rolecall", owner.home / ".local/bin/rolecall"
    launcher = share / "applications/dev.rolecall.Rolecall.desktop"
    icon = share / "icons/hicolor/scalable/apps/dev.rolecall.Rolecall.svg"
    files = {program / name: content for name, content in OLD_INSTALL.items()}
    files[launcher] = OLD_INSTALL[launcher.name].replace("Exec=rolecall", f"Exec={command}")
    files[icon] = OLD_INSTALL[icon.name]
    notes = program / "my-notes.txt"
    for path, content in (files | {notes: "mine\n"}).items():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
    (program / "rolecall").chmod(0o755)
    command.parent.mkdir(parents=True, exist_ok=True)
    command.symlink_to(program / "rolecall")
    run("chown", "-hR", f"{OWNER}:", owner.home / ".local")
    return [*files, command, program / "plugin"], notes


def records(workspace):
    """Every row in the Workspace's database, Profile and Applications included."""
    with tempfile.TemporaryDirectory() as copied:
        for path in workspace.glob("rolecall.sqlite*"):
            shutil.copy(path, copied)
        with contextlib.closing(sqlite3.connect(Path(copied) / "rolecall.sqlite")) as database:
            tables = [name for name, in database.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")]
            return {name: sorted(map(repr, database.execute(f'SELECT * FROM "{name}"'))) for name in tables}


def follow_the_guide(record, cleanup):
    """Run the commands that the upgrade guide gives for an unfinished pacman record."""
    guide = (SOURCE / "docs/handbook/operations/upgrade-and-rollback.md").read_text()
    section = guide.partition("### Repair an unfinished record on Arch Linux\n")[2].partition("\n## ")[0]
    look, repair = re.findall(r"```sh\n(.*?)```", section, re.DOTALL)
    seen = subprocess.run(["sh", "-c", look], text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT).stdout
    assert f"'rolecall-{record}'" in seen and "No package owns /usr/lib/rolecall" in seen, seen
    assert "is owned by" not in seen, seen
    aside = Path("/root/rolecall-unfinished")
    assert not aside.exists()
    cleanup.callback(shutil.rmtree, aside, ignore_errors=True)
    print(seen, flush=True)
    subprocess.run(["sh", "-c", repair], text=True, input="y\n")  # fails for a file that was not installed yet
    assert (aside / "program").exists() and not Arch().exists() and not Arch.program.parent.exists()
    print("ok: the guide's commands clear it away", flush=True)


def same(before, after, what):
    if before == after:
        return
    changed = [key for key in before | after if before.get(key) != after.get(key)]
    raise AssertionError(f"{what} changed: {changed}")


@contextlib.contextmanager
def ai_client(account, *command, **options):
    """An AI client's Rolecall server, which runs until the client closes it."""
    with account(*command, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, **options) as client:
        try:
            deadline = time.monotonic() + 30
            while b"rolecall\0mcp" not in Path(f"/proc/{client.pid}/cmdline").read_bytes():
                assert time.monotonic() < deadline, "the AI client's server did not start"
                time.sleep(0.05)
            yield client
            assert client.poll() is None, "the update closed the AI client"
        finally:
            client.stdin.close()


@contextlib.contextmanager
def temporary_folder(scratch, *options):
    """A disk of its own for the Owner's temporary files, which must be empty again afterwards."""
    folder = scratch / "temporary"
    folder.mkdir()
    run("mount", "-t", "tmpfs", "-o", ",".join(["mode=1777", *options]), "tmpfs", folder)
    try:
        yield {"TMPDIR": str(folder)}
        assert not list(folder.iterdir()), f"left behind: {list(folder.iterdir())}"
    finally:
        run("umount", "--lazy", folder)
        folder.rmdir()


def check_real_cosign(owner, machine, scratch):
    script = (SOURCE / "scripts/install.sh").read_text()
    assert script.endswith('\n{ main "$@"; }')
    accepted = "Verified the release signature"
    refused = "no matching CertificateIdentity found"
    # GitHub or Sigstore can be down for a moment. Anything but the two right answers fails in the end.
    for last in (False, False, True):
        with temporary_folder(scratch) as temporary:
            # The real internet, without the stand-in for GitHub.
            env = {"HOME": str(owner.home), "LANG": "C.UTF-8"} | owner.without_cosign | temporary
            real = subprocess.run(["timeout", "180", "sh", "-c", script.removesuffix('{ main "$@"; }') + REAL_CHECK % machine],
                                  env=env, preexec_fn=owner.become, text=True, stdin=subprocess.DEVNULL,
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        if real.returncode == 0 and real.stdout.count(accepted) == 1 and refused in real.stdout:
            break
        assert not last, f"the real Cosign check failed three times, so GitHub or Sigstore may be down:\n{real.stdout}"
        print(f"{real.stdout}the real Cosign check failed, trying again", flush=True)
        time.sleep(20)
    assert "downloads Cosign v" in real.stdout, real.stdout
    print(real.stdout + "ok: the real Cosign accepts v0.12.0, and refuses it as another version", flush=True)


@contextlib.contextmanager
def nearly_full_disk(folder):
    """Put folder on a small disk, and yield what makes room on it."""
    def mount(size, *options):
        run("mount", "-t", "tmpfs", "-o", ",".join([f"size={size}m", "mode=755", *options]), "tmpfs", folder)

    used = int(run("du", "-sm", folder).split()[0])
    with tempfile.TemporaryDirectory() as kept:
        run("cp", "-a", f"{folder}/.", kept)
        mount(used + 20)
        try:
            run("cp", "-a", f"{kept}/.", folder)
            # An open file keeps its space after the package manager deletes it.
            files = [path.open("rb") for path in folder.rglob("*") if path.is_file()]

            def make_room():
                for file in files:
                    file.close()
                mount(used * 3, "remount")

            try:
                yield make_room
            finally:
                for file in files:
                    file.close()
        finally:
            run("umount", "--lazy", folder)  # the kernel can take a moment to let go of a closed program


def check(system, old, new, scratch, cleanup):
    github = GitHub(scratch)
    owner = Owner(scratch, github, cleanup)
    machine = {"x86_64": "amd64", "aarch64": "arm64"}[os.uname().machine]
    check_real_cosign(owner, machine, scratch)
    file = f"rolecall_linux_{machine}.{system.file}"
    old_version, new_version = system.version(old), system.version(new)
    tag = f"v{new_version}"
    base = github.release(tag, file, new)
    cleanup.callback(system.remove)
    system.install(old)

    command = update_card(owner, tag)
    print(f"Rolecall {old_version} shows:\n{command}\n", flush=True)
    assert command == (f"curl -fsSL 'https://raw.githubusercontent.com/{REPO}/{tag}/scripts/install.sh' | "
                       f"ROLECALL_VERSION='{tag}' ROLECALL_UPDATE={system.name} sh")
    with_wget = update_card(owner, tag, owner.without_curl)
    assert with_wget == command.replace("curl -fsSL", "wget -nv -O -")

    # An AI client's first visit leaves a lock file in the Workspace, which is not the update's doing.
    assert owner.start("/usr/bin/rolecall", "mcp", stdin=subprocess.DEVNULL).wait(timeout=30) == 0
    exported, rows = owner.export(), records(owner.workspace)
    home, program = tree(owner.home), tree(system.program.parent)
    right, wrong = (PROMPT, PASSWORD.encode() + b"\n"), (PROMPT, b"not the password\n")

    def refused(name, *wants, answers=(), command=command, env=(), script_arrived=True):
        output = ""
        try:
            status, output = owner.paste(command, answers, env)
            # The status of "curl | sh" is that of sh, which has nothing to run without the script.
            assert status != 0 or not script_arrived, "the command reported success"
            for want in wants:
                assert want in output, f"missing {want!r}"
            assert system.state() == system.working(old_version), system.state()
            assert run("/usr/bin/rolecall", "--version").strip() == f"rolecall v{old_version}"
            same(program, tree(system.program.parent), "the installed program")
            same(home, tree(owner.home), "the home folder")
            assert owner.export() == exported
        except AssertionError as error:
            raise AssertionError(f"{name}: {error}\n{output}") from None
        print(f"ok: {name}", flush=True)
        github.cut, github.online = None, True
        github.release(tag, file, new)
        if shutil.which("faillock"):  # Arch stops an account after three wrong passwords
            run("faillock", "--user", OWNER, "--reset")

    def updated(name, *wants, answers, env=()):
        status, output = owner.paste(command, answers, env)
        assert status == 0 and f"Updated Rolecall to {new_version}" in output, output
        for want in wants:
            assert want in output, f"missing {want!r}:\n{output}"
        assert system.state() == system.working(new_version), system.state()
        assert run("/usr/bin/rolecall", "--version").strip() == f"rolecall v{new_version}"
        same(home, tree(owner.home), "the home folder")
        assert owner.export() == exported
        print(f"ok: {name}", flush=True)

    def put_old_back():
        system.install(old)
        same(program, tree(system.program.parent), "the installed program")

    now = f"Rolecall {system.recorded(old_version)} is installed."
    still, stays = f"This command changed nothing. {now}", "cancelled or did not finish"
    github.online = False
    refused("no internet", "curl: (", script_arrived=False)
    github.online = False
    refused("no internet, with wget", "failed", command=with_wget, env=owner.without_curl, script_arrived=False)
    for missing in (0, 6, 1):
        github.cut, github.missing = "/install.sh", missing
        refused(f"script arrives without {missing or 'half of its'} bytes", "curl: (", script_arrived=False)
    github.missing = 0
    github.cut = f"/{file}"
    refused("package stops downloading partway", "could not download", still)
    github.files[base + "checksums.txt"] = f"{'0' * 64}  {file}\n".encode()
    refused("wrong checksum", "checksum mismatch", still)
    github.release(tag, file, new, signed_as=f"v{old_version}")
    refused("signature of another release", "did not verify", still)
    github.release(tag, file, old)
    refused("older package under the new version", f"the download is not Rolecall {new_version}", still)
    refused("wrong password", stays, f"Now: {now}", answers=[wrong] * 3)
    refused("cancelled at the password", answers=[(PROMPT, CTRL_C)])
    if system.name == "arch":
        refused("cancelled at pacman's question", stays, f"Now: {now}", answers=[right, (PROCEED, b"n\n")])
    for name, want, trusted, cut, disk in (
        ("another file in place of Cosign", "not the file this script expects", False, None, []),
        ("Cosign stops downloading partway", "could not download Cosign", True, ".apk", []),
        ("no space for Cosign", "could not download Cosign", True, None, ["size=512k"]),
        ("a temporary folder that runs no programs", "may not allow programs", True, None, ["noexec"]),
    ):
        expects_stand_in = github.offer_cosign(machine)
        if trusted:
            github.files[f"https://raw.githubusercontent.com/{REPO}/{tag}/scripts/install.sh"] = expects_stand_in
        github.cut = cut
        with temporary_folder(scratch, *disk) as temporary:
            refused(name, "downloads Cosign v", want, still, env=owner.without_cosign | temporary)
    with system.locked():
        refused("another program is installing software", "wait for\nit to finish", f"Now: {now}", answers=[right])
    for name, package, more in system.variants(new, scratch):
        github.release(tag, file, package)
        refused(name, stays, f"Now: {now}", answers=[right, *more])

    def swap_the_download():
        for download in Path("/tmp").glob(f"*/{file}"):
            if download.owner() == OWNER:
                download.write_bytes(old.read_bytes())
        return right[1]
    refused("download changes after the check", "the download changed after it was checked", still,
            answers=[(PROMPT, swap_the_download)])
    with ai_client(owner.start, "/usr/bin/rolecall", "mcp") as client:
        refused("an AI client is open", f"still open (process {client.pid})", still)
    other = scratch / "other-home"
    add_workspace(other, "nobody")
    with ai_client(subprocess.Popen, ["/usr/bin/rolecall", "mcp"], user="nobody", cwd=other,
                   env={"HOME": str(other), "PATH": "/usr/bin"}) as client:
        refused("another person's AI client is open", f"maybe for another person (process {client.pid})", still, answers=[right])

    # Another program updates Rolecall between this command's first look and the password.
    github.meanwhile = lambda: system.install(new)
    status, output = owner.paste(command, [right])
    github.meanwhile = None
    assert status != 0 and "changed while this command was running" in output, output
    assert f"This command changed nothing. Rolecall {system.recorded(new_version)} is installed." in output, output
    assert system.state() == system.working(new_version), system.state()
    put_old_back()
    print("ok: installed by another program meanwhile", flush=True)

    install = [right] + ([(PROCEED, b"y\n")] if system.name == "arch" else [])
    with nearly_full_disk(system.program.parent) as make_room:
        system.fill_the_disk(cleanup)
        if system.name == "arch":
            status, output = owner.paste(command, install)
            assert status != 0 and stays in output and "Updated Rolecall" not in output, output
            print("ok: the disk fills up, and the update says that it did not finish", flush=True)
        else:
            refused("the disk fills up", stays, f"Now: {now}", answers=install)
        make_room()
        updated("the same command works after making room", answers=install)
    put_old_back()

    github.files[f"https://raw.githubusercontent.com/{REPO}/{tag}/scripts/install.sh"] = github.offer_cosign(machine)
    with temporary_folder(scratch) as temporary:
        updated("updated without Cosign on the computer", "downloads Cosign v", "Verified the release signature",
                answers=install, env=owner.without_cosign | temporary)
    github.release(tag, file, new)
    put_old_back()

    updated(f"updated {old_version} to {new_version}", answers=install)
    for name, damage in system.damages():
        damage()
        updated(f"the same command repairs {name}", "installs it again", answers=install)

    # The same version can be packaged twice. Neither command may go back to the first one.
    quick = command.replace(f" ROLECALL_UPDATE={system.name}", "")
    newer = system.newer_revision(new, scratch)
    system.install(newer)
    revision = system.state()
    status, output = owner.paste(quick)
    assert status == 0 and "already installed" in output and system.state() == revision != system.working(new_version), output
    main_file(system).write_text("fictional damage")
    for again in (command, quick):
        status, output = owner.paste(again)
        assert status != 0 and "is newer than" in output and "but some of its files are missing or changed" in output, output
    print("ok: a newer revision of the package stays, for the quick installer too", flush=True)
    system.install(old)
    status, output = owner.paste(quick, install)
    assert status == 0 and "Updated Rolecall" in output and system.state() == system.working(new_version), output
    print("ok: the quick installer updates an older package", flush=True)

    if system.name == "arch":
        system.stop_partway(new)
        before = tree(system.program.parent)
        status, output = owner.paste(command)
        assert status != 0 and f"record of Rolecall {system.recorded(new_version)} is unfinished" in output, output
        assert "This command changed nothing." in output, output
        same(before, tree(system.program.parent), "the program folder")
        print("ok: an install that lost power is named, and left alone", flush=True)
        follow_the_guide(system.recorded(new_version), cleanup)
    else:
        system.remove()

    # Install from nothing. The package manager can also end without installing.
    github.release(tag, file, old)
    status, output = owner.paste(quick)
    assert status != 0 and f"the download is not Rolecall {new_version}" in output, output
    assert "Installed Rolecall" not in output and not system.exists() and not system.program.exists(), output
    print("ok: a first install refuses an older package under the new version", flush=True)
    for name, package, more in system.variants(new, scratch):
        github.release(tag, file, package)
        status, output = owner.paste(quick, [right, *more])
        assert status != 0 and stays in output and "No Rolecall system package is installed." in output, output
        assert "Installed Rolecall" not in output and not system.program.exists(), output
        system.remove()  # dpkg can keep settings
    github.release(tag, file, new)
    print("ok: a first install that installs nothing says so", flush=True)
    status, output = owner.paste(quick, install)
    assert status == 0 and "Installed Rolecall." in output and system.state() == system.working(new_version), output
    same(home, tree(owner.home), "the home folder")
    print("ok: a first install works", flush=True)

    # Nothing to do, and no way back to an older version.
    for again, env, want in (
        (command, (), "already installed"),
        (with_wget, owner.without_curl, "already installed"),
        (command.replace(f"ROLECALL_VERSION='{tag}'", "ROLECALL_VERSION='v0.99.0'"), (), "is newer than 0.99.0"),
    ):
        _, output = owner.paste(again, env=env)
        assert want in output, output
        assert system.state() == system.working(new_version), system.state()
    print("ok: same and older versions change nothing", flush=True)

    # An old install in the home folder goes once the package is in place, whichever way it got there.
    (scratch / "listed").mkdir()
    github.release(tag, file, system.with_old_list(new, scratch / "listed"))
    theirs = tree(owner.home / ".rolecall"), tree(owner.home / ".config")
    for way, how, answers, prepare in (
        ("a first install", quick, install, system.remove),
        ("an update", command, install, lambda: system.install(old)),
        ("running the command again", command, [], lambda: None),
    ):
        prepare()
        gone, notes = put_old_install(owner)
        status, output = owner.paste(how, answers)
        assert status == 0 and system.state() == system.working(new_version), output
        left = [str(path) for path in gone if os.path.lexists(path)]
        assert not left, f"still there: {left}\n{output}"
        assert notes.read_text() == "mine\n" and f"Kept: {notes}" in output, output
        assert "set it to /usr/bin/rolecall" in output, output
        assert "older launcher" not in output and "older command" not in output, output
        same(theirs[0], tree(owner.home / ".rolecall"), "the Workspace folder")
        same(theirs[1], tree(owner.home / ".config"), "the settings")
        print(f"ok: {way} removes the old install and keeps the Owner's file", flush=True)

    # Open the records in the new version. It may add its first-open backup beside them.
    with owner.start("/usr/bin/rolecall", "--browser", "--no-open", stdin=subprocess.DEVNULL,
                     stdout=subprocess.PIPE, stderr=subprocess.PIPE) as app:
        assert "http://127.0.0.1" in (app.stdout.readline() or app.stderr.read())
        app.send_signal(signal.SIGINT)
        app.communicate(timeout=30)
    same(rows, records(owner.workspace), "the Profile or an Application")
    assert owner.export() == exported
    print("ok: the new version opens every record unchanged", flush=True)


def main():
    if len(sys.argv) != 3 or os.getuid() != 0:
        sys.exit(__doc__)
    old, new = (Path(name).resolve(strict=True) for name in sys.argv[1:])
    system = Deb() if old.suffix == ".deb" else Arch()
    accounts = [account.pw_name for account in pwd.getpwall()]
    if system.exists() or system.program.exists() or SUDOERS.exists() or OWNER in accounts or Path("/home", OWNER).exists():
        sys.exit("Rolecall or this test's account is already on this machine. Use a clean one.")
    with contextlib.ExitStack() as cleanup:
        scratch = Path(cleanup.enter_context(tempfile.TemporaryDirectory(prefix="rolecall-update-")))
        scratch.chmod(0o755)
        check(system, old, new, scratch, cleanup)


if __name__ == "__main__":
    main()
