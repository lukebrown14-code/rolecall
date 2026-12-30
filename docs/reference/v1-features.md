# V1 features

Open issues labelled `v1`, grouped by theme. Issue numbers are in brackets.

# 1. Electron desktop app

- Rolecall opens in an Electron window on macOS, Linux and Windows (#502).
- The hand-written macOS and Linux window is removed (#516).
- Today opens on a copy of the example Workspace (#518).
- The window closes cleanly, and an incomplete install explains itself (#519).
- The Go code serves the Desktop app to a parent process over a private pipe (#505).
- Folder picker, web links, reload, Show in folder, theme and downloads work (#507, #529).
- Each system gets its standard menus and shortcuts (#530).
- Reminders arrive as system notifications on macOS and Linux (#531).
- Startup and problem handling work from the first run (#528).
- Job-ad text cannot reach the Owner's files, and Electron contacts nothing by itself (#508).
- Electron's sandbox and memory are proven on Ubuntu 24.04 early (#506).
- Release builds ship Electron packages for all three systems (#546).

# 2. Data safety and upgrades

- A full backup is saved before V1 first opens an existing Workspace, or it does not open (#521).
- Fictional Workspaces from each old release are collected for upgrade tests (#523).
- An upgrade test reports anything lost or changed (#524).
- Upgrades are proven to lose nothing on macOS, Linux and Windows, for every change (#515).
- Tests for the safe first open land first, skipped until #521 passes them (#520).

# 3. Workspace lock and file privacy

- The Workspace lock works on Windows, so the app and an AI client cannot overwrite each other (#503).
- Tests for the Windows lock use real separate processes (#522).
- Windows keeps Workspace files private, as Linux and macOS already do (#533).

# 4. Windows

- An installer for Windows 10 and 11 (x64) needs no WSL (#512).
- The Desktop app and Browser mode work fully (#509).
- PDFs build on Windows (#534).
- An AI client can start `rolecall mcp` on Windows (#535).
- Owners who move from WSL keep all their data (#536).
- The Go tests run on Windows for every change (#504).
- Free code signing is applied for through SignPath. V1 does not wait for the answer (#526).

# 5. macOS

- A macOS 13 or later app and install script (#511).

# 6. Linux

- An Ubuntu 24.04 or later and Debian 13 package (#510).
- A Fedora package (#538).
- An Arch Linux and Arch Linux ARM package (#539).
- Upgrades remove only the old program files. Tests come first (#540, #541).
- Less memory without a graphics card: about 770 MiB down to about 330 MiB. Ships in 0.10.x, before V1 (#525).

# 7. Updates

- The Owner can allow update checks, or click **Check for updates** (#513).
- An Update button, pop-up and copyable command appear on every system (#552).
- An update is backed up, downloaded and checked before install (#554).
- **Install and restart** works on Windows (#555) and Linux (#556).
- A what's new pop-up appears after an update. Settings keeps every version's Release notes (#551).
- The Owner picks the look from clickable prototypes (#550).
- Tests show that an update never loses data before the installer starts (#553).
- The full spec is #558.

# 8. Release and docs

- Release notes are written in plain English, not as an automatic list of pull requests (#549).
- An upgrade guide covers upgrading to V1 or going back (#544).
- The other guides are updated to describe the Electron app (#545).

# 9. Testing on real computers

- Test on an Apple Silicon Mac (#542).
- Test on the old Windows laptop, with Browser mode (#543).
- Test on real Linux computers, Arch Linux ARM and Ubuntu 24.04 (#514).

# 10. Gates

- Gate A: is the Electron foundation sound? (#527)
- Gate B: is Owner data safe? Two models review it separately (#537).
- Gate C: a security review before any build is shared (#532).
- Gate D: is V1 ready to release? (#547)
- Gate E: are updates safe? Two models review it separately (#557).
