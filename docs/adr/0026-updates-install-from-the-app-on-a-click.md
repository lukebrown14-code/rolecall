---
status: accepted
supersedes: 0025 (the update check "installs nothing" and only tells the Owner)
---
# Updates install from inside the app, but only when the Owner clicks

ADR-0025 said the update check installs nothing. The Owner does not want people to leave the app to
update. So on Windows and Linux an **Update** button now downloads and installs the new version.
Nothing installs without that click. This adds a way to lose data, so most of this record is about
preventing that.

## Decisions

### Checking

- **Automatic checks stay opt-in.** First run asks, and says that GitHub will see the internet
  address and that no Profile or Application data is sent. Rolecall reads GitHub Releases when it
  opens, at most once a day. A failed automatic check says nothing.
- **"Check for updates" stays in Settings**, beside the current version. Clicking it makes one check
  and does not turn automatic checks on. If that check fails, it says so.
- **Only finished releases are offered**, never test versions.
- Go makes the check and the download. Electron still makes no network requests of its own.

### Installing

- **The button appears only when a newer version exists.** It shows the Release notes for every
  version the Owner would gain, then **Install and restart** or **Not now**.
- **A full Workspace backup comes first, every time.** If it fails, the update stops. Rolecall keeps
  the latest three of these backups and never deletes one the Owner made.
- **Rolecall installs only what it can prove this project released.** It checks the signature itself,
  so the Owner needs no extra tool. There is no "install anyway".
- **A running AI client is never forced to close.** It may be saving. Rolecall asks the Owner to close
  it, then offers **Try again**.
- **If anything fails, the old version stays** and the Owner is told why. Linux asks for the
  administrator password in a system window.
- **macOS and Browser mode show a command to copy.** Electron's built-in updater needs a signed app on
  macOS, and Rolecall never pays for signing. Browser mode may be running the build without a
  window, which is not a system package.
- **There is no going back from inside the app.** A newer version may have changed the Workspace. The
  guide covers restoring the backup, and warns that later changes are not in it.

### Telling the Owner

- **A pop-up at the bottom right** says "Update available" once per version, or "Rolecall was updated"
  after an update. It goes after 10 seconds, and waits while the mouse or keyboard focus is on it.
- **Security updates are labelled** and shown once a day until installed. They still need a click.
- **Every release needs plain-English Release notes.** An agent drafts them and the Owner approves
  them. The app and GitHub show the same text, and a release without them does not go out. "What's
  new" in Settings lists them from 1.0 onwards and works offline.

## Considered options

- **Show steps or open a download page, and install nothing.** The least work and risk, but it sends
  the Owner out of the app. On macOS a browser download also brings a security warning.
- **Install updates automatically.** Rejected. Nothing should change on the Owner's computer without
  their say.
- **An Update button on macOS too.** The install script already swaps the app safely, so this may
  work. It is untested and left until after V1.

## Consequences

- **A broken updater cannot deliver its own fix.** Each system waits for real update tests and a
  separate safety review.
- **Installing from the app starts in v1.1, on Linux and Windows.** The Owner decided this on
  1 January 2027, because it held up testing v1.0 on real computers. In v1.0 the **Update** button
  shows the Release notes and a command to copy (#710). That command makes no backup, so Rolecall
  asks the Owner to save one first. Fedora follows with its package in v1.x.
- The updater needs its own code for Windows and for each kind of Linux package.
- Owners on 0.10.x have no update check, so the app cannot tell them about V1. They run the install
  command once, and the upgrade guide says so.
- The look is not decided here. The Owner picks from clickable prototypes first.
