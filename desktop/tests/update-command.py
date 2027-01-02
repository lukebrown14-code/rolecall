"""Run the update command that an installed Rolecall shows, and check that nothing is lost.

Usage, as root on a disposable Debian, Ubuntu or Arch machine: update-command.py OLD NEW

OLD and NEW are packages for this machine. NEW is a finished version, such as 1.0.0. The test
serves NEW as a release from this machine, so nothing is published or downloaded. The app, curl
and install.sh run as they ship: they reach the stand-in for GitHub through the usual proxy and
certificate settings, which only this test's own account has. Cosign is a stand-in too, because
only GitHub can sign a release. The password prompt, apt and pacman are real.
"""
import contextlib
import fcntl
import hashlib
import html
import http.cookiejar
import http.server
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

COSIGN = """#!/bin/sh
# Stands in for a real signature: the bundle names who signed and what.
[ "$1 $3 $5" = "verify-blob --bundle --certificate-identity" ] || exit 2
[ "$(cat "$4")" = "$6 $(sha256sum < "$2")" ] || { echo "no matching signature" >&2; exit 1; }
"""


def run(*command, **options):
    return subprocess.run(command, check=True, text=True, stdout=subprocess.PIPE, **options).stdout


class Deb:
    name, file, program = "deb", "deb", Path("/opt/rolecall/rolecall")

    def version(self, package):
        return run("dpkg-deb", "-f", package, "Version").strip().replace("~", "-")

    def install(self, package):
        run("apt-get", "install", "-y", package)

    def state(self):
        return run("dpkg-query", "-W", "-f=${Status} ${Version}", "rolecall") + run("dpkg", "--audit")

    def working(self, version):
        return f"install ok installed {version.replace('-', '~')}"

    def remove(self):
        subprocess.run(["dpkg", "--purge", "rolecall"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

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
            root, changed = scratch / "variant", scratch / "variant.deb"
            run("dpkg-deb", "-R", package, root)
            change(root)
            run("dpkg-deb", "-Znone", "-b", root, changed)
            shutil.rmtree(root)
            yield name, changed, []


class Arch:
    name, file, program = "arch", "pkg.tar.zst", Path("/usr/lib/rolecall/rolecall")

    def version(self, package):
        return run("pacman", "-Qp", package).split()[1].rsplit("-", 1)[0]

    def install(self, package):
        run("pacman", "-U", "--noconfirm", package)

    def state(self):
        return run("pacman", "-Q", "rolecall").strip() + run("pacman", "-Qkq", "rolecall")

    def working(self, version):
        return f"rolecall {version}-1"

    def remove(self):
        subprocess.run(["pacman", "-R", "--noconfirm", "rolecall"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    @contextlib.contextmanager
    def locked(self):
        lock = Path("/var/lib/pacman/db.lck")
        lock.touch(exist_ok=False)
        try:
            yield
        finally:
            lock.unlink()

    def variants(self, package, scratch):
        root, changed = scratch / "variant", scratch / "variant.pkg.tar"
        root.mkdir()
        run("bsdtar", "-xpf", package, "-C", root)
        with open(root / ".PKGINFO", "a") as info:
            info.write("depend = rolecall-test-missing\n")
        run("bsdtar", "-cf", changed, "-C", root, *sorted(os.listdir(root)))
        shutil.rmtree(root)
        yield "needs a newer system", changed, [(SKIP, b"y\n")]


class GitHub:
    """Answers for GitHub's addresses through a proxy on this machine."""

    def __init__(self, scratch):
        self.online, self.files, self.cut = True, {}, None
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
                body = github.files.get(address)
                self.send_response(404 if body is None else 200)
                body = b"" if body is None else body if isinstance(body, bytes) else body.read_bytes()
                self.send_header("Content-Length", str(len(body)))
                self.send_header("Connection", "close")
                self.end_headers()
                if github.cut and address.endswith(github.cut):
                    body = body[:len(body) // 2]
                self.wfile.write(body)

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Proxy)
        self.server.daemon_threads = True
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def release(self, tag, name, package, signed_as=None):
        """Publish package under tag, as scripts and release.yml would."""
        base = f"https://github.com/{REPO}/releases/download/{tag}/"
        sums = f"{hashlib.sha256(package.read_bytes()).hexdigest()}  {name}\n".encode()
        signer = f"https://github.com/{REPO}/.github/workflows/release.yml@refs/tags/{signed_as or tag}"
        self.files |= {
            f"https://api.github.com/repos/{REPO}/releases?per_page=100": json.dumps(
                [{"tag_name": tag, "body": f"Fictional notes for {tag}"}]).encode(),
            f"https://raw.githubusercontent.com/{REPO}/{tag}/scripts/install.sh": SOURCE / "scripts/install.sh",
            base + name: package,
            base + "checksums.txt": sums,
            base + "checksums.txt.sigstore.json": f"{signer} {hashlib.sha256(sums).hexdigest()}  -\n".encode(),
        }
        return base


class Owner:
    """A new account with fictional records, whose sudo asks for a password."""

    def __init__(self, scratch, github):
        run("useradd", "--create-home", "--shell", "/bin/bash", OWNER)
        run("chpasswd", input=f"{OWNER}:{PASSWORD}\n")
        SUDOERS.write_text(f"{OWNER} ALL=(ALL:ALL) ALL\n")
        SUDOERS.chmod(0o440)
        self.account = pwd.getpwnam(OWNER)
        self.home = Path(self.account.pw_dir)
        self.workspace = self.home / ".rolecall/workspace"
        self.workspace.parent.mkdir()
        shutil.copytree(SOURCE / "fixtures/old-releases/v0.12-full", self.workspace, symlinks=True)
        (self.home / ".config/rolecall").mkdir(parents=True)
        (self.home / ".config/rolecall/config.toml").write_text(f'workspace = "{self.workspace}"\ntheme = "dark"\n')
        run("chown", "-R", f"{OWNER}:", self.home)

        stand_ins, no_curl = scratch / "bin", scratch / "no-curl"
        stand_ins.mkdir()
        (stand_ins / "cosign").write_text(COSIGN)
        (stand_ins / "cosign").chmod(0o755)
        no_curl.mkdir()
        for program in Path("/usr/bin").iterdir():
            if program.name != "curl":
                (no_curl / program.name).symlink_to(program)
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
        """Run command in a terminal. Each answer is a prompt to wait for and what to type."""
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
                os.write(terminal, answers.pop(0)[1])
            elif not answers and PROMPT.search(output[seen:]):
                os.write(terminal, CTRL_C)
                unexpected = True
        status = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
        os.close(terminal)
        text = output.decode(errors="replace").replace("\r\n", "\n")
        assert not answers, f"never asked {answers}:\n{text}"
        assert not unexpected, f"asked for the password:\n{text}"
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


def records(workspace):
    """Every row in the Workspace's database, Profile and Applications included."""
    with tempfile.TemporaryDirectory() as copied:
        for path in workspace.glob("rolecall.sqlite*"):
            shutil.copy(path, copied)
        with contextlib.closing(sqlite3.connect(Path(copied) / "rolecall.sqlite")) as database:
            tables = [name for name, in database.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")]
            return {name: sorted(map(repr, database.execute(f'SELECT * FROM "{name}"'))) for name in tables}


def same(before, after, what):
    if before == after:
        return
    changed = [key for key in before | after if before.get(key) != after.get(key)]
    raise AssertionError(f"{what} changed: {changed}")


def check(system, old, new, scratch):
    github = GitHub(scratch)
    owner = Owner(scratch, github)
    machine = {"x86_64": "amd64", "aarch64": "arm64"}[os.uname().machine]
    file = f"rolecall_linux_{machine}.{system.file}"
    old_version, new_version = system.version(old), system.version(new)
    tag = f"v{new_version}"
    base = github.release(tag, file, new)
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

    def refused(name, *wants, answers=(), command=command, env=()):
        output = ""
        try:
            status, output = owner.paste(command, answers, env)
            assert status != 0, "the command reported success"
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

    still = f"Nothing was changed. Rolecall {system.working(old_version).split()[-1]} is still installed."
    github.online = False
    refused("no internet", "curl: (", command=f"set -o pipefail; {command}")
    github.online = False
    refused("no internet, with wget", command=f"set -o pipefail; {with_wget}", env=owner.without_curl)
    github.cut = "/install.sh"
    refused("script stops downloading partway", "curl: (", command=f"set -o pipefail; {command}")
    github.cut = f"/{file}"
    refused("package stops downloading partway", "could not download", still)
    github.files[base + "checksums.txt"] = f"{'0' * 64}  {file}\n".encode()
    refused("wrong checksum", "checksum mismatch", still)
    github.release(tag, file, new, signed_as=f"v{old_version}")
    refused("signature of another release", "did not verify", still)
    github.release(tag, file, old)
    refused("older package under the new version", f"the download is not Rolecall {new_version}", still)
    refused("wrong password", "cancelled or could not be installed", still, answers=[wrong] * 3)
    refused("cancelled at the password", answers=[(PROMPT, CTRL_C)])
    if system.name == "arch":
        refused("cancelled at pacman's question", "cancelled or could not be installed", still, answers=[right, (PROCEED, b"n\n")])
    with system.locked():
        refused("another program is installing software", "wait for it to finish", still, answers=[right])
    for name, package, more in system.variants(new, scratch):
        github.release(tag, file, package)
        refused(name, "cancelled or could not be installed", still, answers=[right, *more])
    with owner.start("/usr/bin/rolecall", "mcp", stdin=subprocess.PIPE, stdout=subprocess.DEVNULL) as client:
        try:
            deadline = time.monotonic() + 30
            while b"rolecall\0mcp" not in Path(f"/proc/{client.pid}/cmdline").read_bytes():
                assert time.monotonic() < deadline, "the AI client's server did not start"
                time.sleep(0.05)
            refused("an AI client is open", f"still open (process {client.pid})", still)
            assert client.poll() is None, "the update closed the AI client"
        finally:
            client.stdin.close()

    answers = [right] + ([(PROCEED, b"y\n")] if system.name == "arch" else [])
    status, output = owner.paste(command, answers)
    assert status == 0 and f"Updated Rolecall to {new_version}" in output, output
    assert system.state() == system.working(new_version), system.state()
    assert run("/usr/bin/rolecall", "--version").strip() == f"rolecall v{new_version}"
    same(home, tree(owner.home), "the home folder")
    assert owner.export() == exported
    print(f"ok: updated {old_version} to {new_version}", flush=True)

    # Nothing to do, and no way back to an older version.
    for again, env, want in (
        (command, (), "already installed"),
        (with_wget, owner.without_curl, "already installed"),
        (command.replace(f"ROLECALL_VERSION='{tag}'", "ROLECALL_VERSION='v0.99.0'"), (), "which is newer than 0.99.0"),
    ):
        _, output = owner.paste(again, env=env)
        assert want in output, output
        assert system.state() == system.working(new_version), system.state()
    print("ok: same and older versions change nothing", flush=True)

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
    if system.program.exists() or SUDOERS.exists():
        sys.exit("Rolecall or this test's account is already on this machine. Use a clean one.")
    scratch = Path(tempfile.mkdtemp(prefix="rolecall-update-"))
    scratch.chmod(0o755)
    try:
        check(system, old, new, scratch)
    finally:
        system.remove()
        SUDOERS.unlink(missing_ok=True)
        subprocess.run(["userdel", "--remove", OWNER], stderr=subprocess.DEVNULL)
        shutil.rmtree(scratch)


if __name__ == "__main__":
    main()
