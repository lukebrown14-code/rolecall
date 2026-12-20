# Phase 1 final review (R7)

Reviewed `origin/Rewrite/MCP_Desktop` at `59bd439` on 2026-12-14. Each step below ran from a
clean checkout, with a temporary HOME and copies of `fixtures/workspace`. No real Workspace was
used.

## Verdict

**Go: the Owner's real Workspace can be connected to `rolecall mcp` and `rolecall serve` built
from this branch, with the four conditions below.** The guards that protect the Owner's data
held in every test:

- the Workspace lock;
- the build's link check, which fetches only links that are in the Profile;
- `.previous/` copies of replaced text;
- refusal of stale edits and moves;
- localhost only, with the token, Origin and Host checks;
- path, symlink and archive refusals.

Conditions:

1. Build from this branch. The install script and `go install …@latest` still install v0.7.4,
   which has no `mcp` or `serve` (problem 2).
2. Commit the Workspace's git repository first, then run `rolecall doctor --fix`.
3. Do not run `import_csv.py`, `meta.py create` or `migrate.py` while `rolecall serve` or an MCP
   client is writing. The scripts do not take the Workspace lock (problem 8).
4. Read the docs below as out of date. They still describe the terminal app, the `f`/`p`/`F`
   handoff and Python builds.

**No-go for a public release** until problems 1 to 4 are fixed.

## How it was run

- **Machine:** linux arm64. pandoc 3.14 and typst 0.15.1 were not installed, so the release
  binaries went into a scratch folder. Chromium was the Playwright headless shell.
- **Network:** every web request ran in a separate network namespace with no internet. A stub
  served ads, a Greenhouse board and the Profile's links at a public-looking address, through a
  scratch CA (`SSL_CERT_FILE`) and a private `/etc/hosts`. The stub logged every request.
- **Clients:**
  - MCP: a stdio client written for this review, which started the server from the command
    `claude mcp add -s user rolecall -- rolecall mcp` wrote into a temporary Claude config.
  - Desktop app: `rolecall serve --no-open`, driven by Playwright, plus direct HTTP for the
    races.
  - The lite TUI was skipped, because the TUI is dropped.

## Results

| Step | Result |
|---|---|
| 1. Build and install | `go build ./cmd/rolecall` works as written. The install script works (checksum checked) but installs v0.7.4, which has no `mcp` or `serve`. `rolecall init` and `rolecall doctor` work, and doctor finds the Plugin beside the binary. `claude mcp add`, `codex mcp add` and `opencode mcp add` work as written. opencode wrote `opencode.json` into the folder it ran in |
| 2. MCP end to end | Passed: `fetch_ad` (direct, through a Jora redirect, and refusals for 404, 500, loopback, `file:` and addresses with credentials). Then `capture_lead` (with `location` and `work_arrangement`; a duplicate was refused), `set_fit`, `write_document`, `update_jd`, `update_application`, `write_cv`, `read_cv`, `build_documents` (Lead → Draft, 2 PDFs), `build_cv`, `run_sweep` (board stub, blocker and area filtering), `check_listings` (gone, closed, live, login wall, timeout), `check_workspace`, `check_rules`, `apply_rules`, `record_manual_search`, `move_application`, and all four resources. One mismatch: `rolecall://profile/form-answers` errors carry no `code` (problem 3) |
| 3. Desktop app | Passed: Lead → Draft, then Undo; Draft → Applied (with "anyway" and `sent/` saved); Interviewing → Offer → Rejected with a close reason. A stale Move and a stale Dismiss were both refused. Edit with Location, Work arrangement and next step, then emptied, then Undo. Add with Fetch the ad, Location and arrangement. Bulk Move of two Leads. Profile: create `writing-preferences.md`, edit `projects.md`, Undo (bytes restored). Settings: rule edit saved to `workspace.json`. The Help page works. No JS errors; no Build button, shortcuts or palette |
| 4. Concurrency | Nothing lost. Three races ran at the same instant: a desktop Edit, an MCP `update_application` and a `set_fit` on one `meta.yml` (12 rounds). A desktop JD edit raced an MCP `update_jd` (10 rounds, in both orders). A desktop Move raced an MCP move (3 rounds). Each write either landed or was refused with a message: "meta.yml changed since you opened this", or "Not moved · changed to … elsewhere". When the desktop won, MCP's `update_jd` kept the desktop text in `.previous/`. Two servers capturing one ad saved it once. A 20 s `check_listings` fetch did not hold the lock: a desktop save during it took under 0.01 s |
| 5. Docs against code | Many stale statements; see below |
| 6. R2 and R6 | Fixed, apart from the items marked open in the table below |
| 7. Security | All passed; see the table below |
| Tests | `go test ./...` passes with a clean `PATH`. One test fails when `rolecall` is on `PATH` (problem 11) |

### Security spot checks

| Check | Result |
|---|---|
| The link check visits only Profile links | Pass. A resume held `github.com/alexquinn` (in the Profile) and an attacker URL carrying the Owner's email address. The stub saw only the GitHub request; the other link is reported as `not checked: not in the Profile` |
| No writes outside allowed files | Pass. `git status` after the MCP runs and the desktop runs showed only the expected files. Each of these was refused and left the target untouched: an `id` with `../`, `/etc`, `_archive/`, a symlinked folder, a symlinked `gaps.md` pointing outside, a symlinked `out/`, `cv/out/` and `jobs/`, and `file=../../workspace.json` |
| Localhost only | Pass. `ss` shows `127.0.0.1:<random port>` only, and the MCP server listens on nothing. A bad `Host` gets 403; no cookie gets 401; a POST without a token, with a wrong Origin or with no Origin gets 403. The cookie is `HttpOnly; SameSite=Strict; Path=/<random>`, and the CSP is `default-src 'none'`. Traversal in `/files/*` and `/static/` gets 404 |
| Errors never quote file contents | Pass. A malformed `meta.yml` gets "line 4 cannot be read" (MCP and desktop). Malformed form answers name the key, not the value. 404 and 500 bodies, and a dead link's body, are not repeated. A symlinked outside file is named, not read |

## Problems, ranked, as fix-up tasks

| # | Title | Files | Done when |
|---|---|---|---|
| 1 | Rewrite the README and harness guide for the desktop app and MCP | `README.md`, `docs/harnesses.md`, `plugin/skills/help/app.md` | The README introduces `rolecall serve` and `rolecall mcp` first. No page tells a new user to set `harness = '… {skill} {dir}'`, press `f`/`p`/`F`/`b`, or install Python to build. `app.md` describes the desktop screens |
| 2 | Say which install gives the MCP server and desktop app | `README.md`, `docs/harnesses.md` | Until Y7 ships a release, the install-script and `go install` sections say they install v0.7.x without `mcp`/`serve`, and point to Build |
| 3 | Give the form-answers resource the documented error codes | `internal/mcp/resources.go`, `docs/reference/mcp.md`, `create-profile` and `answer-questions` skills | A missing file and a malformed file come back with `not_found` and `malformed` that a client can read (for example in the error `data`, or `-32002` for not found). A test reads both. Or docs/reference/mcp.md:246-249 and the two skills describe the real reply |
| 4 | Record the Owner's decisions in the ADRs and docs/reference/mcp.md | new ADR superseding parts of 0010 and 0011; `docs/adr/0012…md`; `docs/reference/mcp.md` | No ADR promises a Lite TUI, the `h` key, an Open Harness button, a `terminal` setting or "no lock". docs/reference/mcp.md is no longer "draft/proposed", and its "Opening the Harness" section is gone |
| 5 | Bring GLOSSARY.md and SCHEMA.md up to the current writers | `GLOSSARY.md`, `SCHEMA.md` | No GLOSSARY entry describes a Lite TUI, and the Handoff entry matches the decision. SCHEMA's opening names the desktop app and the MCP server. Its MCP row lets `build_documents` append `Draft` (an R2 contract gap, still open) |
| 6 | Mark docs/reference/spec.md as the terminal app's spec, or retire it | `docs/reference/spec.md` | The opening says it covers the TUI until Y4. Or a desktop/MCP spec replaces lines 1-24 and the Handoff and Build sections |
| 7 | Ignore the lock file and kept copies in the Workspace's git | `internal/store` init (`InitializeStarterWorkspace`), `cmd/rolecall/init.go` | `rolecall init` writes a Workspace `.gitignore` with `.rolecall-lock` (and decides on `.previous/`), as #345 described; a test checks it |
| 8 | Warn that the Plugin's scripts take no lock | `plugin/README.md`, `import-applications` skill | plugin/README.md:98 and the import skill say to stop `rolecall serve` and MCP clients while `import_csv.py`, `meta.py create` or `migrate.py` run |
| 9 | Fix `build_cv`'s "pass --headline" | `internal/build/profile.go:145` | The message names the `headline` parameter; a test checks it |
| 10 | Keep `aggregator_url` when an aggregator redirects | `internal/sweep/ad.go`, `internal/mcp/fetch_tools.go:77` | A listing link that answers 30x to the employer gives `aggregator_url` and no "listing site's own copy" warning (stub test) |
| 11 | Make the empty-Workspace test independent of `PATH` | `internal/web/tests/empty_test.go:53` | `go test ./internal/web/tests` passes with a `rolecall` binary on `PATH` |
| 12 | Set `openWorldHint: false` where no network is used | `internal/mcp/tools.go` | The read tools, `capture_lead`, `update_application` and `record_manual_search` send `false`, since the MCP default is `true` |
| 13 | Make the init, doctor and first-run text desktop-first | `cmd/rolecall/init.go:120`, `internal/doctor/setup.go:188`, `internal/web` first-run summary | init's next steps name `rolecall serve` and `rolecall mcp`. Doctor's Editor hint does not name the TUI's `6 › This machine`. The desktop summary does not warn about a Harness command it cannot use |
| 14 | Remove comments naming deleted scripts | `internal/mcp/read_tools.go:427,437`, `internal/sweep/check.go:3` and others | `grep` for `check-jobs.py`, `sweep.py --test-source` and `build.py` in Go comments finds only porting notes that say "ported from" |
| 15 | Decide whether `check_workspace` names a symlinked `jobs/` | `internal/store` folder check, `docs/reference/mcp.md:100` | A symlinked `jobs/` is a finding (reads follow it, writes refuse it), or the docs say why not |

Nits, no task needed:

- MCP messages mix absolute and Workspace-relative paths.
- `get_application` shows `built: true` beside `out_of_date: true`, while GLOSSARY.md:191 says an
  out-of-date PDF is not Built.
- harnesses.md:46-48 leaves opencode out of the clients that add a server per folder by default.

## Stale statements (file:line)

| File:line | Says | Code or decision now |
|---|---|---|
| README.md:3, 17 | "Run your job search from the terminal", "a local job tracker for the terminal" | Desktop app first; `rolecall serve` is not in the README at all |
| README.md:26-28 | finding jobs still uses the Plugin's scripts | find-jobs uses `run_sweep`, `fetch_ad`, `capture_lead`, `record_manual_search` |
| README.md:31-43 | diagram: TUI hands off to the Harness | AI clients call Rolecall over MCP |
| README.md:110-115, 122 | `rolecall` opens the app; Contact form, `Esc` | TUI path; the desktop app is not mentioned |
| README.md:138 | Sweep and Search rules scripts need Python 3.9 | Both are Go |
| README.md:142-163, 167-169 | key table with `space` palette, `f`/`p`/`F`, `b`/`d`; `harness` enables `f`, `p`, `F` | TUI only; dropped after Y4 |
| README.md:200-202, 205-207 | build needs `python3`; press `b` | the build is Go and runs from `build_documents`/`build_cv`; the desktop app has no Build button |
| README.md:256 | `harness` template with `{skill} {dir}` | TUI only |
| docs/harnesses.md:3-4, 15-27, 96-103, 132-154 | Handoff keys, `{skill}`/`{dir}` templates, "Check the handoff" | TUI only |
| docs/harnesses.md:34-35 | find-jobs saves through scripts | it uses MCP tools |
| docs/reference/mcp.md:1-4 | "draft", "proposed with ADR-0011" | ADR-0011 is accepted; the server ships on this branch |
| docs/reference/mcp.md:19-21 | "the Lite TUI" | there is no Lite TUI |
| docs/reference/mcp.md:30-42 | `h` key, Open Harness button, `terminal` setting | none exists (`internal/web/settings_rest.go:922-923` says there are deliberately no Harness controls) |
| docs/reference/mcp.md:100 | what `check_workspace` lists | it also reports an invalid `blockers` entry in `workspace.json` (R6-1) |
| docs/reference/mcp.md:246-249 | `malformed` / `not_found` errors | JSON-RPC `-32603` with a message only |
| docs/adr/0010…md:5, 10-12, 22, 28-32, 38 | Lite TUI keeps lists, Move and Editor | TUI dropped after Y4 sign-off (docs/archive/desktop-parity-2.md:39) |
| docs/adr/0010…md:24-27 | "with no lock" | `.rolecall-lock` flock since #345 (`internal/store/lock.go`) |
| docs/adr/0010…md:35 | `design/explorations/tui.md` | does not exist |
| docs/adr/0011…md:35-40, 42-44 | `h` replaces `f`/`p`/`F`; `harness` becomes a plain command; doctor flags placeholders; GLOSSARY Handoff reworded | not done: the TUI still has `f`/`p`/`F` (`internal/ui/keymap.go:338-377`) and `{skill}`/`{dir}` (`internal/app/actions.go:439`) |
| docs/adr/0012…md:21-22 | "`rolecall` (Lite TUI)" | `rolecall` is the full TUI |
| docs/adr/0007…md:21-26, 0008…md:9, 23-24 | `rules.py check --apply`, `new-job.py`, `rules.py recheck` | `check_rules`/`apply_rules`, `capture_lead`, `check_listings` |
| GLOSSARY.md:3, 32-34 | "a Desktop app and a Lite TUI" | as above |
| GLOSSARY.md:15 | Settings include Downloads, Plugin, Harness; `Enter` saves, `u` undoes | desktop Settings drop those rows (#363) and use Edit and Undo |
| GLOSSARY.md:38-49 | screens are keys `1`-`6` | desktop masthead: Today, Leads, Drafts, Pipeline, Search all; More › Stats, Profile, Settings |
| GLOSSARY.md:133 | "the Edit form edits the first under Person" | desktop Edit edits every Person |
| GLOSSARY.md:175 | a CV "is built … from the Profile screen" | desktop has no Build; `build_cv` builds it |
| GLOSSARY.md:219, 230-232 | BYOA "only through the MCP server"; Handoff from the TUI | create-profile writes `profile/` directly and import uses scripts; Handoff is TUI only |
| SCHEMA.md:3-4 | writers are the TUI, the scripts and the agent | also the desktop app and the MCP server |
| SCHEMA.md:25, 76-78 | `profile/` and `meta.yml`, `jd.md`, `notes.md` "Written by" the TUI and agent | the desktop app writes them too |
| SCHEMA.md:327 | TUI must not touch `out/` | TUI `b` builds into `out/` |
| SCHEMA.md:332 | MCP `status_log` only through `capture_lead`, `move_application`, `apply_rules` | `build_documents` appends `Draft` (row at :335) |
| SCHEMA.md:454 | `workspace.json` "read by the TUI, which writes…" | the desktop app writes the same keys |
| docs/reference/spec.md:3-9 | "files are the only link", ADR-0001/0003 | superseded by ADR-0010/0011 |
| docs/reference/spec.md:726-765, 774-776 | Handoff keys, `b`, "no Python" fetch failure | TUI only; the fetch is Go |
| plugin/README.md:89-93 | the TUI's Add form fetches ads | the desktop Add form does too |
| plugin/README.md:98 | "Close the TUI" before `migrate.py` | also stop `rolecall serve` and MCP clients |
| plugin/skills/help/app.md:9-10, 80-103 | `rolecall` opens the app; TUI keys | no desktop or `serve` section |

## R2 and R6 re-check

Each finding was checked by running it, unless marked as read.

| Finding | Now |
|---|---|
| R2-1 link check sends data out | Fixed: only Profile links are fetched (stub log) |
| R2-2 build skips the write guard | Fixed: `_archive/` and a symlinked `out/` are refused, and no PDF reached `profile/` |
| R2-3 `run_sweep` through a linked `jobs/` | Fixed: refused, and no report outside |
| R2-4 no copy of replaced text | Fixed: `.previous/` for `set_fit`, `update_jd`, `write_document`, `write_cv` |
| R2-5 lost updates across processes | Fixed: see Concurrency |
| R2-6 Dismissed in two calls | Fixed: Applied → Lead → Dismissed is refused |
| R2-7 website text in errors | Fixed: a dead link says only `HTTP Error 404: Not Found` |
| R2-8 one long line blocks writes | Fixed: a write during a 64 KB-line build took 0.01 s |
| R2-9 stale PDFs count as Ready | Fixed: `write_document` warns, `out_of_date` is shown, and the move is refused without `force` |
| R2-10 no size limits | Fixed: a 301-character title and a 2,001-character `url` are `invalid` |
| R2 lows: tag characters, Profile link outside, linked `cv/out`, archive reads, bad frame | Fixed. A bad frame exits 1, as documented |
| R2 low: symlink swapped mid-call (`os.Root`) | **Open**, as #336 says. It needs a hostile process on the machine |
| R2 contract gap: SCHEMA MCP row omits builds | **Open** (SCHEMA.md:332) |
| R2 prompt injection | Fixed: server instructions, and a data warning on every tool that returns saved text |
| R6-1 invalid RE2 blocker | Fixed: "blockers entry 1 is not valid RE2…", and `check_workspace` reports it |
| R6-2 RE2 classes undocumented | Fixed in SCHEMA.md (read) |
| R6-3 find-jobs never names `fetch_ad` | Fixed (read) |
| R6-4 negation window counts bytes | Fixed: "No Australian citizenship – or “PR” – needed" gives no blocker |
| R6-5 stale words | Fixed in the files R6 named. Some remain in Go comments (problem 14) and ADR-0007/0008 |
| R6-7 symlinked folders invisible | Fixed for track and Application folders ("symlink, not read"). A symlinked `jobs/` is not named (problem 15) |
| R6-8 numeric SmartRecruiters ids | Fixed (read: `idText`) |
| R6-6, 9, 10 and the Python scripts | Left by the Owner's decision; `form-answers.py` is deleted |

## Not checked

- macOS, a real browser window, and Wails (D1).
- Gemini CLI, which is not installed.
- Real job boards and real DNS.
- The TUI, which was skipped by decision.
- `migrate.py` and `import_csv.py` beside a running server.
- The desktop app's Editor buttons, since the only Editor here was `vi`, which they cannot open.
- `go test -race`.
- `pytest plugin/tests`. Only docs changed in this PR.

## Side effects

- `claude mcp add` was first run with the session's own `CLAUDE_CONFIG_DIR` still set. It added
  a `rolecall` entry to this machine's Claude Code user config. The entry was removed at once
  with `claude mcp remove -s user rolecall`; only the server that was there before remains.
  Every later run used a temporary config folder.
- Two network namespaces (`rcapp`, `rcstub`) and a veth pair were made with `sudo ip netns`.
  They are deleted at the end of the review.
