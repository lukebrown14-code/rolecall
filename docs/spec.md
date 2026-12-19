# rolecall: spec

A local, single-Owner job tracker with a Desktop app over one shared core, and an MCP server and
Plugin that let the Owner's AI client (their Harness) write tailored resumes and cover letters
from a locked fact set.

The Owner moves Applications between Statuses, reads them, edits their Profile and Settings, and
tracks deadlines and follow-ups in the Desktop app. A Harness connected to `rolecall mcp`,
following the Plugin's skills, does the AI work (capturing Leads, assessing Fit, writing
tailored documents, running Sweeps, and building PDFs) through typed MCP tools rather than
editing Workspace files directly.

- Decisions: [docs/adr/](adr/) — notably ADR-0002 (Status lives in each folder), ADR-0003
  (`internal/process` is the only process launch boundary), ADR-0005 (Owner data never leaves the
  Workspace), ADR-0010–ADR-0014 (Desktop app over a shared core, MCP as the Harness contract,
  Go + HTMX loopback server in a native window, terminal app dropped).
- Data contract: [`SCHEMA.md`](../SCHEMA.md). Terms: [`GLOSSARY.md`](../GLOSSARY.md).
- Desktop visual and interaction contract: [`DESIGN.md`](../DESIGN.md).
- MCP tool and resource contract: [`docs/mcp.md`](mcp.md).
- Usage and setup: [`README.md`](../README.md) and [`docs/harnesses.md`](harnesses.md).
- Early release history, porting notes, one-time migration and acceptance lists:
  [`history.md`](history.md).

## Roadmap

| Version | Theme | Scope |
|---|---|---|
| v0.1 | personal, works without a harness | Initial tracker layout and behaviour, `SCHEMA.md`, plugin port + rewrite for the schema, data migration |
| v0.1.1 | styling | colour palette (dark and light), status colours, layout tweaks, empty states, header |
| v0.2 | harness + extras | URL fetch in Add, Stats screen, PDF build pipeline |
| v0.3 | reading | Markdown readers for Resume, Cover letter and Gaps |
| v0.4 | search rules and Sources | `search_rules` and the Source registry in `workspace.json`, Settings → Rules and Sources, posting age on Leads, Filtered view, dry-run rule checks, coverage report (ADR-0007) |
| v0.5 | follow-up and review polish | Follow-up due, recording follow-ups, `draft-follow-up` skill, fit words, help |
| v0.6 | documents and checks | Template overrides and ATS-safe templates, the ATS check (dates, headings, Key Skills order, characters, hyphens, fonts), CVs, drift and URL checks on unsent drafts, `rolecall move`, capture that follows aggregators to the employer's ad |
| v0.7 | first run, navigation, data | first-run fixes, `doctor` summary, Profile skeleton from `init`, bulk actions, flexible date input, `next_step`, `contacts`, `close_reason`, `rolecall now`, `rolecall export`, structured fetch failures, `import-applications`, `interview-prep` and `answer-questions` skills, one-vocabulary pass (#188: Pipeline, Closed, one Document set), structural personal-data guard |
| Desktop + MCP | one front end + typed agent contract | Go + HTMX Desktop app (`internal/web`) over shared core (`internal/app`, `internal/store`, `internal/schedule`, `internal/reporting`, `internal/build`, `internal/sweep`, `internal/watch`), stdio MCP server (`rolecall mcp`, `internal/mcp`), Workspace lock (`.rolecall-lock`), native desktop window (ADR-0010–ADR-0014) |

## Repositories

```
rolecall/                                      <workspace>/  (private data repo)
├─ cmd/rolecall/       CLI, Desktop & MCP      ├─ workspace.json
├─ internal/
│  ├─ app/             shared list, form, move ├─ profile/   (master-profile.md, etc.)
│  ├─ build/           Typst/Pandoc PDF build  ├─ cv/        (general.md, attached/, out/)
│  ├─ config/          config.toml load/patch  └─ jobs/<track>/<slug>/
│  ├─ doctor/          setup & privacy checks
│  ├─ mcp/             stdio MCP server
│  ├─ process/         process launch boundary
│  ├─ reporting/       Stats calculations
│  ├─ schedule/        Follow-up, deadlines, Now
│  ├─ store/           meta.yml read/patch, scan, lock
│  ├─ sweep/           Source fetch & check
│  ├─ watch/           fsnotify Workspace watcher
│  └─ web/             Desktop app (HTML + HTMX)
├─ plugin/
│  ├─ .claude-plugin/plugin.json
│  ├─ skills/          create-profile, capture-job, find-jobs, assess-fit, prepare-documents,
│  │                   draft-follow-up, import-applications, interview-prep, answer-questions, help
│  ├─ scripts/         meta.py, sync-github.py, migrate.py, import_csv.py
│  ├─ templates/       resume.typ, cover-letter.typ, brand.typ, fonts/
│  ├─ styles/au.md
│  └─ writing-rules.md
├─ fixtures/workspace/ (test fixture Workspace)
├─ examples/workspace/ (fictional showcase Workspace for README and bug reports)
├─ DESIGN.md · SCHEMA.md · GLOSSARY.md · docs/adr/ · docs/mcp.md
└─ .github/workflows/  (go test, golangci-lint, pytest, ruff, personal-data guard)
```

- The code repo holds no personal data (ADR-0005). The Workspace repo stays private for good.
- Dev loop: register `rolecall/plugin` as a local-path marketplace in Claude Code, so skill
  edits take effect without reinstalling. Other Harnesses read `plugin/skills/` by path.

## Desktop app and core

### Stack and boundaries

- **Desktop app (`internal/web`):** Go `html/template` + HTMX over a loopback server on
  `127.0.0.1:0` behind a per-run secret path, strict `Host`/`Origin` checks, `HttpOnly;
  SameSite=Strict` cookie and strict CSP (ADR-0012). Runs in a native window via `rolecall`
  (ADR-0014), with browser mode kept behind the hidden `--browser` flag (`[--dir PATH] [--no-open]`)
  for troubleshooting, browser preview and design checks. No keyboard shortcuts, no command
  palette, no Build button and no Harness controls (ADR-0013). Visual layout and interaction rules
  live in [`DESIGN.md`](../DESIGN.md).
- **CLI surface (`cmd/rolecall`):** `rolecall [--dir PATH]` launches the native Desktop app
  (auto-creating `~/rolecall` on first run). The headless commands `rolecall mcp [--dir PATH]`,
  `rolecall export [--dir PATH] [--format csv|json | --ics] [--out FILE]`, `rolecall doctor [--fix] [--dir PATH]`
  and `rolecall --version` return before any GUI toolkit is initialised. The legacy `serve`,
  `init`, `move` and `now` subcommands are removed and print a short pointer to their replacement
  before exiting non-zero.
- **MCP server (`internal/mcp`):** `rolecall mcp`, a stdio server over the same core. The only
  way an AI client reads or writes a Workspace (ADR-0011, ADR-0013); contract in [`docs/mcp.md`](mcp.md).
- **Storage and locking (`internal/store`):** the only Go package that reads or writes Workspace
  files. Every write holds `.rolecall-lock` (`flock`) and writes atomically (temp file + rename),
  preserving unknown keys and comments byte for byte and refusing malformed files (`SCHEMA.md`).
- **Process boundary (`internal/process`):** the only package that starts external programs
  (ADR-0003). Shared packages (`internal/app`, `internal/store`, `internal/web`, `internal/mcp`,
  `internal/watch`, etc.) never import a terminal UI toolkit.
- **Live refresh (`internal/watch`):** watches `jobs/` and Application folders with `fsnotify`,
  debounces events, and notifies open Desktop views via Server-Sent Events; Rescan forces a full
  reload.
- **Config (`internal/config`):** `$XDG_CONFIG_HOME/rolecall/config.toml` (when absolute), else
  `~/.config/rolecall/config.toml` (`--dir` overrides `workspace`). Keys and behaviour are
  specified in [`SCHEMA.md`](../SCHEMA.md#configtoml-machine-settings-outside-the-workspace).

### Stats screen

Answers "how is my search going?", filtered by Track (`All` plus each Track in `workspace.json`
and any off-list Track present in Applications). Counts come from `internal/reporting` and
`internal/schedule` so the Desktop app and MCP server agree.

Stats reads each well-formed Application's `status_log` in order (`approx` entries included;
malformed Applications are left out of every figure and noted under Insights as unreadable). A
move and an undo restoring the prior Status within 15 minutes (`reporting.UndoWindow`) cancel
out. A later Status implies the ones it cannot happen without: Interviewing, Offer, Rejected and
Withdrawn imply Applied, and Offer implies Interviewing. An empty log is Lead.

- **Now:** what wants doing today — follow-ups due, next steps within 7 days (on Applications
  not Rejected, Withdrawn or Dismissed), and Leads/Drafts closing within 7 days — linking to the
  views that list them. Hidden when nothing is due.
- **Funnel:** Applications that ever reached each Status (Lead → Draft → Applied → Interviewing
  → Offer), shown beside how many are at that Status now ("Ever reached each Status; views count
  where they are now"). Lead and Draft are optional starts, so a rung can outgrow the one above;
  `reporting.FunnelNote` explains how each rung arrived. Below the funnel: Closed (Rejected +
  Withdrawn), Dismissed on its own (never counted as Closed), and Close reasons grouped by
  frequency when any closed Application carries `close_reason`.
- **Response rate:** Applications that reached Interviewing or Offer ÷ ever Applied, excluding
  Applications sent within `follow_up_days` as too new to judge (`GLOSSARY.md` → Response).
- **Applied per week:** last 12 Monday-start weeks in local time by logged Applied date,
  including empty weeks, with this week's count, peak and 12-week average.
- **By track:** per-Track Applied, Counted (Response denominator), Responses and Rate, busiest
  Track first (ties in `workspace.json` order, off-list Tracks after), plus a line naming Tracks
  with nothing sent. Hidden when filtered to a single Track.
- **Insights:** the top gaps named in `fit.md`'s `## Gaps` sections (`store.CommonGaps`), with
  how many Applications name each and how many active roles it would unlock.

### Profile screen

Shows the Owner's fact set from `profile/` and CVs from `cv/`:

- **Directory:** the `##` sections of `profile/master-profile.md` (with shortened directory
  labels `Key Skills` for `Key Skills keyword pool` and `Never claim` for `Facts that are NOT
  available`, while the content pane keeps the heading as written), followed by the other Profile
  files (`projects.md`, `writing-preferences.md`, `phrasing-bank.md`) and CVs.
- **Contact:** edits the `## Contact` table of `profile/master-profile.md` in place, keeping
  every other section byte for byte (`SCHEMA.md`). Marks missing required fields (`Name`,
  `Email`) with a warning because PDF builds fail without them.
- **Built-in Profile editors:** edits individual sections of `master-profile.md` and whole-file
  text of `projects.md`, `writing-preferences.md` and `phrasing-bank.md` (creating a missing
  file inside an existing `profile/`). A save refuses symlinks, non-regular files, mixed line
  endings, invalid UTF-8/NUL bytes, files over 256 KiB, or concurrent external changes; copies
  the previous version to `profile/.previous/<name>` first; and supports Undo unless the file
  changed since. Resume/Cover letter text, `fit.md` and built PDFs stay out of the Desktop
  app's editor.
- **CVs:** lists `cv/<name>.md` (`general` first) with PDF download and Editor links, plus the
  Owner's general CV attachment (`cv/attached/`). CVs are built through MCP (`build_cv`), not
  from the Desktop app.

### Settings screen

Groups Settings by the file that owns them (`SCHEMA.md`):

- **Appearance (`config.toml`):** `theme` (`system`, `light`, `dark`), `text_size` (`100` or
  `120`), `compact_rows` (Comfortable / Compact).
- **Search (`workspace.json`):** `search_area` (Places and Remote rule) and read-only `blockers`
  count.
- **Rules (`workspace.json`):** `search_rules` (posting age, expiry warning, applicant caps,
  ambiguous age labels, contract length) and `visa` settings.
- **Sources (`workspace.json`):** Source registry list, add/edit form, enable/disable toggle and
  live Source check (`internal/sweep.CheckSource`).
- **Documents (`workspace.json`):** the four Build gates (`letterWordCap`, `letterWordMin`,
  `keySkillsMin`, `keySkillsMax`), validated for coherent ranges.
- **Tracking (`workspace.json` and `config.toml`):** Tracks (add, reorder, remove unused,
  confirm rename across `jobs/` and `jobs/roles.json` without Undo, register unlisted Tracks
  found on Applications) and `follow_up_days` (1–90, default 14).
- **This machine (`config.toml`):** Workspace path (read-only), Editor (warning when missing
  from `PATH` or when a terminal Editor is configured, since windowed Editors are required),
  Downloads folder (when supported by the host), Rescan and Help.
- **Invalid files:** a broken `config.toml` or `workspace.json` shows the parse error and path
  and blocks writes to that file until fixed by hand.

## Plugin skills

| Skill | Writes |
|---|---|
| `capture-job` | new folder: `meta.yml` (`title`, `company`, `track`, `url`, `closes` if stated, first `Lead` entry) + `jd.md` via `capture_lead` |
| `create-profile` | creates or updates the Owner's Profile from a resume or guided questions, then gets Owner approval |
| `find-jobs` | runs the Sweep (`run_sweep`), triages, creates a Lead folder per role worth a look (as `capture-job`; when the ad text cannot be read, `jd.md` is a short stub with the URL and the triage reason, never invented text) |
| `assess-fit` | `fit.md` + `fit:` in `meta.yml` via `set_fit` |
| `prepare-documents` | `resume.md`, `cover-letter.md`, `gaps.md`, sets `resume_only` if chosen, builds them with `build_documents` |
| `draft-follow-up` | `follow-up.md` (a message for the Owner to send; the Desktop app never sends it). It says when the Owner last followed up and reminds them to record the follow-up once sent; recording it is the Owner's action, so the skill never writes `followed_up` |
| `import-applications` | new folders from a CSV export through `import_csv.py` (approximate `status_log`, `notes.md` from the notes column); dry run first, Owner confirms the column and status mapping |
| `interview-prep` | `prep.md` (likely questions, a STAR story from the Profile per gap, questions to ask; nothing the Profile cannot evidence) |
| `answer-questions` | `answers.md` (answers to pasted application-form questions from `jd.md` and the Profile) |

All skills: never append to `status_log` unless the Owner explicitly asks. Never touch
`notes.md`, `sent/`, or the profile fact table without Owner approval.

## Testing

Automated:
- Go `store`: parse and patch round-trips against `fixtures/workspace/` and `fixtures/conformance.json` (unknown keys and comments preserved byte for byte; malformed files refused; atomic write; Workspace locking).
- Go `app`, `schedule`, `reporting`: list/view/sort/filter rules, form validation, move/undo logic, follow-up and deadline calculations, and Stats reports.
- Go `web`: Desktop app forms, actions, live refresh, security gate, Profile, Settings, Stats and empty states exercised through their HTTP routes (`net/http/httptest`) on fixture Workspace copies with stand-ins for external programs.
- Go `mcp`: stdio MCP server tools, resources, permissions and `.previous/` backups.
- Go `build` and `sweep`: PDF build gates and pipeline on `fixtures/workspace` (with `pandoc`, `typst` and `pdftotext` stubbed, plus real builds when installed) and Source collection/checks.
- Go architecture guards: `scripts/check-go.sh` (`gofmt`, `go vet`, `golangci-lint`, ADR-0003 process boundary) and import tests preventing shared packages from importing a terminal UI toolkit.
- Python: the remaining Plugin scripts' tests (`pytest`) on `fixtures/workspace` and `fixtures/conformance.json`, plus `ruff` lint and `scripts/check-personal-data.py`.
- CI runs all checks; see [`CONTRIBUTING.md`](../CONTRIBUTING.md).
