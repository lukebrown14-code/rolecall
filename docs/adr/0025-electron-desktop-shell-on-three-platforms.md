---
status: accepted
superseded-in-part-by: 0026 (the update check "installs nothing" and only tells the Owner)
supersedes: 0014 (the CGo web view shell, one binary with one process, macOS and Linux only), 0012 (no Node toolchain), both from the cutover described below
---
# The Desktop app moves to an Electron shell, on macOS, Linux and Windows

The Owner wants V1 to run on macOS, Linux and Windows. ADR-0014's shell is about 2,000 lines of Go,
C and Objective-C for two systems, and Windows would need a third version. On Linux without a
graphics card it also used more memory and scrolled long lists poorly.

So V1 replaces only the window. Electron shows the HTML screens Rolecall already has, and starts the
Go program as a child process. The screens, the store, the rules and `rolecall mcp` stay.

## Decisions

- **No Owner loses data in the move.** This comes before the release date and every other goal here.
  No installer, update or uninstaller changes or deletes a Workspace, its backups or `config.toml`.
  The first time V1 opens an existing Workspace it saves a full backup beside it, even when the
  format has not changed, and does not open the Workspace if that fails. V1 does not ship until
  upgrade tests on every system show that each Profile, Application and file is unchanged.
- **Go keeps every screen, rule and write.** Electron holds no Workspace logic and never reads or
  writes Workspace files.
- **The loopback server and its gate stay as ADR-0014 describes them.** Electron starts the Go
  program shipped beside it, by absolute path, and receives the single-use sign-in link over a
  private pipe, never as an argument or a file.
- **The same pipe carries the native actions** in `screens.Host`: pick a folder, reveal a file, open
  a link, set the appearance and reload. When the pipe closes, Go finishes any write and exits.
- **Pages get no Electron access.** The sandbox and context isolation are on, Node is off in pages,
  the session stays in memory, only the loopback origin loads in the window, and only `https://`
  links open outside it. Job ads are scraped text and are not trusted.
- **Electron makes no network requests of its own.** Crash upload stays off, and no spell-check
  dictionary is downloaded (ADR-0005). The opt-in update check below is the only one Rolecall adds.
- **`rolecall` stays the Go program**, built without CGo. On its own it opens the Electron app.
  `rolecall mcp`, `doctor` and `export` work as before, so AI client setups do not change. Opening
  the app goes through `internal/process`. Electron starting Go is the one exception to ADR-0003's
  rule on launching programs.
- **Browser mode becomes a documented way to use Rolecall**, for older computers, once it has been
  measured on one. It serves the same computer only. Hosting for another computer is not in V1. The
  build without a window stays.
- **The move changes no design.** The screens carry over as they are. V1's interface polish and new
  features are separate work.
  Note, 2 January 2027: the [Daybook redesign](../../DESIGN.md) also ships in v1.0, as its own work
  after the move. This decision about the window still holds.
- **Rolecall never pays for code signing.** macOS builds stay ad-hoc signed, and the install script is
  the main way to install there, because it avoids the warning a downloaded copy gets. For Windows,
  Rolecall applies to SignPath Foundation, which signs open source projects for free. If it refuses,
  Windows builds ship unsigned with instructions. The Microsoft Store is left until after V1.
- **The Windows version supports Windows 10 and 11 on x64, from v1.1.** An ARM build is later work.
- **Linux moves to system packages**: `.deb` for Ubuntu and Debian, `.rpm` for Fedora and the Arch
  package. Electron's sandbox needs a permission on Ubuntu 24.04 that a copy in the home folder cannot
  set up. The install script picks the package and asks for the administrator password. The sandbox
  is never turned off. It then removes the program files the old script put in the home folder, so AI
  clients do not keep starting the old version, and says what it removed. The Owner moved the Fedora
  package to v1.x on 1 January 2027. Until then the script changes nothing on Fedora and says why.
- **WSL users move with a backup.** They save one in WSL and restore it in the Windows app. The Windows
  app refuses to open a Workspace inside WSL, because the two systems may not respect each other's
  lock.
- **An update check is opt-in and only tells the Owner.** First run asks. It sends nothing about the
  Owner or the Workspace, and installs nothing.
- **Only the system's standard shortcuts are added**: copy, paste, undo typing, zoom, close and quit.
  Rolecall still has none of its own (ADR-0013).
- **All V1 work goes to a `v1` branch.** `main` takes only bug and security fixes, and the memory fix
  for the current shell, released as 0.10.x. `main` is merged into `v1` after each one.
- **Windows needs a real Workspace lock before anyone uses it.** Today the Go code compiles there but
  runs without one, so the Desktop app and an AI client could overwrite each other.
- **`v1.0.0` ships for Linux, and macOS and Windows follow in v1.1.** The Owner changed this on
  1 January 2027; the first plan was one release for all three systems. Mac Owners stay on 0.x until
  then, and must still be able to install it and get its fixes (#712). Windows Owners keep using WSL.
  The macOS and Windows tests keep running. Each system ships once it has passed its checks on a real
  computer. Previews for one system may come earlier, marked as previews. v1.0 releases
  leave out the current shell (#546), and its code is removed in v1.1 (#516). Previews are GitHub
  Actions downloads for a few testers, used only with a copy of a Workspace.
- **Idle memory has a limit of 350 MiB** with the shipped graphics setting, Go included, on the
  example Workspace. Going over it stops the work for a review.

## Considered options

- **Keep the current shell and tune it.** Two settings brought it to 331 MiB, close to Electron's
  304. It remains the least work for macOS and Linux, but leaves Windows to be written.
- **Tauri.** It uses WebKit on Linux as today, with similar memory and scrolling, and adds Rust.
- **Qt Quick** (the plan on `rewrite/qt-quick`, #448). It used about 99 MiB for one screen and is the
  only option tested that might stay under 150 MiB. But every screen must be rebuilt, and that plan
  leaves Windows for later. It is paused, not rejected.
- **React Native.** It has no official Linux version and would also need every screen rebuilt.

The measurements and sources are in
[the framework comparison](../research/desktop-framework-comparison.md).

## Consequences

- **Graphics acceleration defaults to off.** The
  [Ubuntu package test](../research/electron-ubuntu-24-04.md) measured all five runs below 350 MiB
  with acceleration off. A machine with a working graphics card still needs a hand check for
  scrolling and memory. The measured memory exceeds the Qt plan's 150 MiB target.
- **Without paid signing, macOS warns about a downloaded copy**, and Windows may warn or refuse to
  run it. Electron's built-in updater cannot be used on macOS, because it needs a signed app.
- **The download grows by over 120 MB**, from 9 to 21 MB today.
- **Rolecall ships Chromium and Node, so it must ship their security fixes.** Electron supports its
  latest three major versions and releases a new one every 8 weeks.
- The build gains Node and npm packages, which need pinning and checking like Go modules.
- macOS 13 becomes the minimum. `docs/handbook/setup/install.md` promises 12 today.
- Linux users no longer install GTK 4 or WebKitGTK 6.0 for the Desktop app, but Electron's sandbox
  needs setting up in each Linux package.
- GLOSSARY.md, the spec and the user guides keep describing the current shell until the cutover.
