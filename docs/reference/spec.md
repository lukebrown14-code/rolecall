# rolecall: spec

A local, single-Owner job tracker with a Desktop app over one shared core, and an MCP server and
Plugin that let the Owner's AI client (their Harness) write tailored resumes and cover letters
from a locked fact set.

The Owner moves Applications between Statuses, reads them, edits their Profile and Settings, and
tracks deadlines and follow-ups in the Desktop app. A Harness connected to `rolecall mcp`,
following the Plugin's skills, does the AI work (capturing Leads, assessing Fit, writing
tailored documents, running Sweeps, and building PDFs) through typed MCP tools rather than
editing Workspace files directly.

- Decisions in [docs/adr/](../adr) cover the process boundary (ADR-0003), private Workspace data
  (ADR-0005), Desktop and MCP (ADR-0010–ADR-0014), SQLite and recovery (ADR-0016), and attached
  PDFs and the opt-in Harness handoff (ADR-0017).
- Data contract: [`SCHEMA.md`](SCHEMA.md). Terms: [`GLOSSARY.md`](../../GLOSSARY.md).
- Desktop visual and interaction contract: [`DESIGN.md`](../../DESIGN.md).
- MCP tool and resource contract: [`docs/reference/mcp.md`](mcp.md).
- Usage and setup: [`README.md`](../../README.md) and [`docs/harnesses.md`](../harnesses.md).
- Early release history, porting notes, one-time migration and acceptance lists:
  [`history.md`](../archive/history.md).

## Roadmap

| Version | Theme | Scope |
|---|---|---|
| v0.1 | personal, works without a harness | Initial tracker layout and behaviour, `SCHEMA.md`, plugin port + rewrite for the schema, data migration |
| v0.1.1 | styling | colour palette (dark and light), status colours, layout tweaks, empty states, header |
| v0.2 | harness + extras | URL fetch in Add, Stats screen, PDF build pipeline |
| v0.3 | reading | Markdown readers for Resume, Cover letter and Gaps |
| v0.4 | search rules and Sources | `search_rules` and the Source registry in `workspace.json`, Settings → Listing limits and Job boards, posting age on Leads, Filtered view, dry-run rule checks, coverage report (ADR-0007) |
| v0.5 | follow-up and review polish | Follow-up due, recording follow-ups, `draft-follow-up` skill, fit words, help |
| v0.6 | documents and checks | Template overrides and ATS-safe templates, the ATS check (dates, headings, Key Skills order, characters, hyphens, fonts), CVs, drift and URL checks on unsent drafts, `rolecall move`, capture that follows aggregators to the employer's ad |
| v0.7 | first run, navigation, data | first-run fixes, `doctor` summary, Profile skeleton from `init`, bulk actions, flexible date input, `next_step`, `contacts`, `close_reason`, `rolecall now`, `rolecall export`, structured fetch failures, `import-applications`, `interview-prep` and `answer-questions` skills, one-vocabulary pass (#188: Pipeline, Closed, one Document set), structural personal-data guard |
| v1 | SQLite Workspace | shared database for structured records, verified one-time migration, and full Workspace backup and restore |
| Desktop + MCP | one front end + typed agent contract | Go + HTMX Desktop app (`internal/desktop/screens`) over shared core (`internal/tracker`, `internal/store`, `internal/schedule`, `internal/reporting`, `internal/documents`, `internal/sweep`, `internal/watch`), stdio MCP server (`rolecall mcp`, `internal/mcp`), Workspace lock (`.rolecall-lock`), native desktop window (ADR-0010–ADR-0014) |

## Repositories

```
rolecall/                                      <workspace>/  (private data)
├─ cmd/rolecall/       CLI, Desktop & MCP      ├─ rolecall.sqlite
├─ internal/
│  ├─ config/          config.toml load/patch  ├─ profile/   (managed Profile files)
│  ├─ desktop/                                ├─ cv/        (general.md, attached/, out/)
│  │  ├─ screens/      HTML and HTMX           └─ jobs/<track>/<slug>/
│  │  └─ window/       native window
│  ├─ documents/       Typst/Pandoc PDF build
│  ├─ doctor/          setup & privacy checks
│  ├─ mcp/             stdio MCP server
│  ├─ process/         process launch boundary
│  ├─ reporting/       Stats calculations
│  ├─ schedule/        Follow-up, deadlines, Now
│  ├─ store/           SQLite, managed files, migration, locking
│  ├─ sweep/           Source fetch & check
│  ├─ tracker/         lists, forms, moves and undo
│  └─ watch/           fsnotify Workspace watcher
├─ plugin/
│  ├─ .claude-plugin/plugin.json
│  ├─ skills/rolecall/  SKILL.md and references/ for individual workflows
│  ├─ templates/       resume.typ, cover-letter.typ, brand.typ, fonts/
│  ├─ styles/au.md
│  └─ writing-rules.md
├─ fixtures/workspace/ (test fixture Workspace)
├─ examples/workspace/ (fictional showcase Workspace for README and bug reports)
├─ DESIGN.md · SCHEMA.md · GLOSSARY.md · docs/adr/ · docs/reference/mcp.md
└─ .github/workflows/  (go test, golangci-lint, pytest, ruff, personal-data guard)
```

- The code repo holds no personal data (ADR-0005). The Workspace repo stays private for good.
- Dev loop: register `rolecall/plugin` as a local-path marketplace in Claude Code, so skill
  edits take effect without reinstalling. Other Harnesses read `plugin/skills/` by path.

## Desktop app and core

### Stack and boundaries

- **Desktop app (`internal/desktop/screens`):** Go `html/template` + HTMX over a loopback server on
  `127.0.0.1:0` behind a per-run secret path, strict `Host`/`Origin` checks, `HttpOnly;
  SameSite=Strict` cookie and strict CSP (ADR-0012). Runs in a native window via `rolecall`
  (ADR-0014), with browser mode kept behind the hidden `--browser` flag (`[--dir PATH] [--no-open]`)
  for troubleshooting, browser preview and design checks. No keyboard shortcuts, no command
  palette and no Build button (ADR-0013). An opt-in handoff sends supported tasks to the AI client through
  a configured adapter (ADR-0017). Visual layout and interaction rules live in [`DESIGN.md`](../../DESIGN.md).
- **CLI surface (`cmd/rolecall`):** `rolecall [--dir PATH]` launches the native Desktop app
  (auto-creating `~/.rolecall/workspace` on first run). The headless commands `rolecall mcp [--dir PATH]`,
  `rolecall export [--dir PATH] [--format csv|json | --ics] [--out FILE]`, `rolecall doctor [--fix] [--dir PATH]`
  and `rolecall restore BACKUP NEW-DIR` return before any GUI toolkit is initialised, as does
  `rolecall --version`. The legacy `serve`,
  `init`, `move` and `now` subcommands are removed and print a short pointer to their replacement
  before exiting non-zero.
- **MCP server (`internal/mcp`):** `rolecall mcp`, a stdio server over the same core. The only
  way an AI client reads or writes a Workspace (ADR-0011, ADR-0013); contract in [`docs/reference/mcp.md`](mcp.md).
- **Connect your AI** is always available in Settings and linked from the first
  page. It offers copyable, user-wide MCP and skill setup commands for Claude Code,
  Codex, Gemini CLI and opencode 2 on macOS, Linux and Windows. The MCP command points to
  the open Workspace. The skill command uses the installed Plugin path. The page shows the
  last client name and time for that Workspace, when available. See
  [Connect a Harness](../harnesses.md).
- **Storage and locking (`internal/store`):** Desktop and MCP share `rolecall.sqlite` for structured
  records. SQLite transactions protect structured changes, and the Workspace lock coordinates
  managed file writes. Legacy Workspaces import once and keep `.rolecall-original/` for migration
  recovery. Full backups preserve both the database and managed files. See [`SCHEMA.md`](SCHEMA.md).
- **Process boundary (`internal/process`):** the only package that starts external programs
  (ADR-0003). Shared packages (`internal/tracker`, `internal/store`, `internal/desktop/screens`, `internal/mcp`,
  `internal/watch`, etc.) never import a terminal UI toolkit.
- **Live refresh:** watches managed file changes with `internal/watch` and observes SQLite commits.
  Server-Sent Events notify open Desktop views. Rescan forces a full reload.
- **Config (`internal/config`):** `$XDG_CONFIG_HOME/rolecall/config.toml` (when absolute), else
  `~/.config/rolecall/config.toml` (`--dir` overrides `workspace`). Keys and behaviour are
  specified in [`SCHEMA.md`](SCHEMA.md#configtoml-machine-settings-outside-the-workspace).

### How it's going

Answers "how is my search going?" in sentences, with the figures folded behind each. Filtered by
Track (`All` plus each registered Track and any off-list Track present in Applications). Every count
comes from `internal/reporting`. Nothing is a score.

It reads each Application's Status history in order (`approx` entries included; malformed
Applications are left out of every figure, and the page says how many). A move and an undo restoring
the prior Status within 15 minutes (`reporting.UndoWindow`) cancel out. A later Status implies the
ones it cannot happen without: Interviewing, Offer, Rejected and Withdrawn imply Applied, and Offer
implies Interviewing. An empty log is Lead.

- **The first line:** Applications that reached Interviewing or Offer ÷ ever Applied, excluding
  Applications sent within `follow_up_days` as too new to judge (`GLOSSARY.md` → Response). With
  none old enough, this line is all the page shows.
- **Each week:** Applications sent in each of the last 12 Monday-start weeks, and the average of the
  last eight full ones.
- **By Track:** the two Tracks with the best Response rate, compared once each has five counted
  Applications. Under ten points apart is too close to call. Left out on one Track.
- **How far:** Applications that ever reached each Status beside how many are there now. Lead and
  Draft are optional starts. A "there now" count opens the Applications it counted.
- **Why they ended:** Closed (Rejected and Withdrawn) by `close_reason`, most frequent first.
- **Gaps:** the gaps `fit.md` names most. Each opens the Applications that name it
  (`/applications?gap=`).

### Compare

Puts the Applications at Offer and Interviewing side by side (`/compare`), in the order of their
dates. Where an offer has a reply date, a line divides what the Owner will know before it from what
comes after. Yearly pay in one currency is drawn on one scale, with the offer marked. `show=` names
the chosen ones once `chosen=1` is set.

### Profile screen

Shows the Owner's fact set from `profile/` and CVs from `cv/`:

- **Directory:** two groups. **You** works on its own: Contact, Reusable answers, General CV,
  Private notes, Import and History. **What your AI uses** holds what a client writes documents
  from: Headlines and summary, Experience, Projects, Education, Skills, Evidence and Writing
  rules, then the Owner's own sections and other CVs. It is folded away until a client has
  connected, or one of its pages is open. A page with nothing in it says Empty. Small related
  parts share a page (Key Skills and Technical Skills; Never claim, Writing preferences and the
  Phrasing bank), and each keeps an address of its own.
- **What the AI may do:** a line on the pages a client writes from says whether it can change the
  Profile, from the Profile Guardrail, or that none is connected.
- **Contact:** edits the `## Contact` table of `profile/master-profile.md` in place, keeping
  every other section byte for byte (`SCHEMA.md`). Marks missing required fields (`Name`,
  `Email`) with a warning because PDF builds fail without them. Fields the form has no box for
  are shown and kept.
- **Reusable answers:** the answers of `form-answers.yml` and the common questions not answered yet, each saved by
  itself with Undo. Questions always asked on the form are left out.
- **Experience, Projects and Education:** each job, project or course reads as a list of what was
  done, with a field that adds another point. **Edit job** opens its parts: details, job titles,
  and what was done. Each part saves on its own, with Undo beside it, and changes only its own
  lines. Entries can be added, moved up and removed. An entry not in the usual layout
  (`SCHEMA.md`) is edited as Markdown in its place. A part changed meanwhile is not saved over:
  the Owner is shown both and picks. **Edit all of it as text** opens the whole section.
- **Lists:** a part that is only a list, such as the skills or what never to claim, takes or loses one
  line at a time. Headlines have a field for each Track. Anything else in the part keeps it as
  text with its editor.
- **Built-in Profile editors:** edits individual sections of `master-profile.md` and whole-file
  text of `projects.md`, `writing-preferences.md` and `phrasing-bank.md` (creating a missing
  file). A save refuses mixed line endings, invalid UTF-8/NUL bytes, files over 256 KiB, or concurrent external changes; keeps
  every version in `rolecall.sqlite`; and supports Undo unless the file
  changed since. Resume/Cover letter text, `fit.md` and built PDFs stay out of the Desktop
  app's editor.
- **CVs:** `cv/general.md` with its PDF download and the Owner's general CV attachment
  (`cv/attached/`); any other `cv/<name>.md` has a page of its own. CVs are built through MCP
  (`build_cv`), not from the Desktop app.

### Settings screen

A directory names each page and shows its current value. Every setting is changed where it is
shown: choices and switches save at once, and typed fields offer Save and Cancel once edited.
Saved, with Undo, and refusals appear beside the setting. A typed value is not saved over a
change made meanwhile: the Owner is shown both and picks. Each page ends with where it is stored
(`SCHEMA.md`).

Your job search:

- **Tracks:** add, reorder, pause, and register unlisted Tracks found on Applications. A
  Track's own page holds what it searches differently from Job search, its target roles, how to
  present the Owner, rename (after a confirm, without Undo) and remove (only while unused and
  without target roles).
- **Reminders:** `follow_up_days` (1–90, default 14), the warning before an ad expires
  (`search_rules.expiry_warning_days`, in the Workspace) and the four alerts.

This computer, stored in `config.toml` except for backups:

- **Appearance:** `theme` (`system`, `light`, `dark`) and `text_size` (`100` or `120`).
- **Folders and editor:** Workspace path, Switch Workspace, Editor (warning when missing from
  `PATH` or when a terminal Editor is configured, since windowed Editors are required;
  the Owner approves each new Editor command once, in a native message or with
  `rolecall approve-editor`, before it first starts),
  Downloads folder (when supported by the host) and Reload files.
- **Backup and export:** back up, restore a copy, and the portable export.
- **Updates:** the version, a check for a newer one, automatic checks, and the Release notes.

What your AI uses, stored in the Workspace and folded away until a client has connected:

- **About your AI:** what a client can read, each with a link to where it is changed.
- **Connect your AI:** the last client to connect, and the commands that add Rolecall to one.
- **What it may change:** Block, Ask each time or Allow for each of the six kinds of change an AI client
  can make (ADR-0024), each starting at Ask each time, and All six at once, which says so when the six
  differ. A looser mode opens a warning that nothing saves past until **Accept the risk**; the
  acceptance covers only the modes the warning described. A change of mode has no Undo. The page
  lists the fixed protections and says that some clients answer prompts automatically, so Ask each
  time is weaker than Block, and that Guardrails do not stop an AI with direct access to the
  Workspace files.
- **Job search:** Places, the preferred place, Remote rule, work arrangement, salary, `visa`
  settings, the lowest Fit and Interest to keep, what to look for, and read-only `blockers`.
- **Job boards:** the Source registry: on or off, when each was last searched and how far to trust
  it, add/edit form and live check (`internal/sweep.CheckSource`). Whether searches use a board, and its
  applicant limit, are under Limits for this board.
- **Ads to skip:** `search_rules` for posting age, contract length, title words and
  ambiguous age labels.
- **Document limits:** the resume length and the four Build gates (`letterWordCap`,
  `letterWordMin`, `keySkillsMin`, `keySkillsMax`), each range saved together.

Desktop reports migration errors without importing invalid legacy records. A published Workspace
with a missing or unsupported database needs a complete backup restored to a new folder. See [ADR-0016](../adr/0016-sqlite-workspace.md).

## Plugin workflows

The Plugin exposes the Rolecall skill (`plugin/skills/rolecall/SKILL.md`), which routes requests to focused guides under `plugin/skills/rolecall/references/`.

| Guide | Purpose and MCP writes |
|---|---|
| `import-applications` | imports Applications from a CSV/TSV export via `import_applications` after an Owner-approved preview |
| `create-profile` | creates or updates the Profile via `profile_onboarding` (or Profile tools after Owner review) |
| `capture-conversation` | records explicit or confirmed facts and reusable answers via `capture_evidence`, `correct_evidence`, `capture_form_answer` and `correct_form_answer` |
| `edit-profile` | edits or restores Profile sections/files and retires facts (`replace_profile_section`, `replace_profile_file`, `retire_evidence`, `restore_profile_version`) |
| `remove` | removes or restores form answers, Documents, attached files, CVs, Tracks and target roles (`delete_*`, `remove_*`, `restore_*`) |
| `settings` | updates or restores Workspace settings and search preferences (`update_settings`, `edit_source`, `restore_setting`, `save_search_preferences`) |
| `capture-job` | fetches and saves a manual Lead and its `jd.md` via `fetch_ad` and `capture_lead` |
| `edit-application` | corrects or restores Application fields, Interest, `notes.md` and Status (`edit_application`, `set_interest`, `edit_notes`, `restore_application_version`, `move_application`) |
| `find-jobs` | checks saved listings and rules, runs `run_sweep` and Harness searches, deduplicates via `lookup_discovery` and saves qualifying Leads via `discover_lead` (incomplete or inaccessible ads are reported for review, never invented) |
| `lookup` | read-only lookup of saved Applications, deadlines and overdue follow-ups (`list_applications`, `get_application`) |
| `track-positioning` | manages Tracks, target role families and Track positioning (`create_track`, `save_target_role`, `save_track_positioning`, `apply_track_suggestion`) |
| `career-advice` | read-only career direction, transferable-skill and Resume gap advice grounded in `rolecall://profile` |
| `assess-fit` | saves structured Fit and predicted Interest via `set_role_assessment` (or legacy `set_fit`) |
| `prepare-documents` | writes `resume.md`, `gaps.md` and `cover-letter.md` (or `cv/<name>.md`), adjusts Template presets and builds PDFs via `build_documents` / `build_cv` |
| `answer-questions` | drafts `answers.md` from `jd.md`, Profile and `form-answers.yml`, and records stated salary expectations |
| `submit` | coordinates an Owner-approved browser submission attempt via `browser_submission` (`prepare` → `approve` → `confirm` / `not_received`), or records one the Owner submitted themselves (`owner_submitted`). Keeps a record of each form for review (`save_form_record`, `list_form_records`) |
| `interview-prep` | saves private per-event interview or assessment practice via `save_interview_preparation` (preserving any legacy `prep.md` intact) |
| `draft-follow-up` | writes `follow-up.md` for the Owner to send (never sets `followed_up`, which records the Owner's own action) |
| `help` / `app` | read-only help on Rolecall screens, CLI commands and setup |

Workflow-driven Status changes require the Owner’s explicit request, except Status changes that are part of a tool’s documented behavior. Never touch
`notes.md`, `sent/`, or the profile fact table without Owner approval.

## Testing

Automated:
- Go `store`: parse and patch round-trips against `fixtures/workspace/` and `fixtures/conformance.json` (unknown keys and comments preserved byte for byte; malformed files refused; atomic write; Workspace locking).
- Go `tracker`, `schedule`, `reporting`: list/view/sort/filter rules, form validation, move/undo logic, follow-up and deadline calculations, and Stats reports.
- Go `desktop/screens`: Desktop app forms, actions, live refresh, security gate, Profile, Settings, Stats and empty states exercised through their HTTP routes (`net/http/httptest`) on fixture Workspace copies with stand-ins for external programs.
- Go `mcp`: stdio MCP server tools, resources, permissions and `.previous/` backups.
- Go `documents` and `sweep`: PDF build gates and pipeline on `fixtures/workspace` (with `pandoc`, `typst` and `pdftotext` stubbed, plus real builds when installed) and Source collection/checks.
- Go architecture guards: `scripts/check-go.sh` (`gofmt`, `go vet`, `golangci-lint`, ADR-0003 process boundary) and import tests preventing shared packages from importing a terminal UI toolkit.
- Python: checks of the Plugin's skills, packaging and gazetteer (`pytest`), plus `ruff` lint and `scripts/check-personal-data.py`.
- CI runs all checks; see [`CONTRIBUTING.md`](../../CONTRIBUTING.md).
