# How the Rolecall app works

Reference for the `help` skill. For the words and marks the app draws, its **More › Settings ›
Help** page is authoritative; for the Owner's own paths, `rolecall doctor` is.

## The two programs

- `rolecall serve` is the desktop app: it opens the Workspace in the Owner's browser, on this
  machine only. The link it prints holds a secret that works until it stops: never repeat it.
- `rolecall mcp` is the MCP server: an AI client (the Harness) starts it over stdio and works the
  Workspace through its tools: capture a Lead, set a Fit, write and build documents, sweep the
  Sources. The skills call these tools. The app never starts the client, and has no Build button.
- Both lock the Workspace while they write, so they can run together. The Python scripts do not
  (see Scripts below).
- The terminal app (`rolecall` with no command) remains until the Owner signs off desktop parity,
  then it is dropped. Its keys, its Handoff and its `harness` setting are not covered here; point
  the Owner to `rolecall serve`, and to the app's own `?` help if they still use it.
- A build from source has `serve` and `mcp`. The install script and `go install` give v0.7.4, which
  has neither: if `rolecall mcp --help` fails, that is why (README.md, Installation).

## Setup

```sh
rolecall init [DIR]   # creates the Workspace (default ./rolecall) and its local git repo; asks nothing
rolecall serve        # opens the desktop app; --no-open prints the link instead, --dir PATH serves another Workspace
rolecall doctor       # checks the Workspace, its privacy, typst, pandoc, Python, fonts, Plugin and the MCP server; --fix makes the Workspace private
rolecall move [--force] [--application-id ID] FOLDER STATUS   # moves an Application to a Status as the app does; Applied also saves sent/ and its manifest.yml (needs --force while its PDFs are not built)
rolecall now [--days N] [--list]   # one plain line: Follow-up due items, next steps and close dates within N days (7)
rolecall export [--format csv|json | --ics] [--out FILE]   # every Application as CSV or JSON, or next steps and close dates as .ics
```

`now` and `export` only read the Workspace and take `--dir PATH`; `export` writes only where `--out` says.

First run: **More › Profile › Fill in Contact** (Name and Email are required, and print on every
document). Connect the AI client with `claude mcp add rolecall -- rolecall mcp` (or the `codex`,
`gemini` or `opencode` equivalent), install the Plugin, then run the `create-profile` skill for
the rest of the Profile. Tracks, the Search area, Search rules and Sources are set in
**More › Settings**.

## Workspace layout

```text
<workspace>/
├─ workspace.json                 # Tracks, Search area, Search rules, Sources
├─ profile/master-profile.md      # the Profile; its ## Contact table is on every document
├─ profile/form-answers.yml       # optional answers to what forms always ask; never on a resume
├─ cv/                            # CVs (general.md …) and the resume create-profile imported
│  └─ out/<name>/*.pdf            # built CVs (the `build_cv` tool); download them from More › Profile
└─ jobs/<track>/<folder>/         # one folder per Application
   ├─ meta.yml                    # title, company, track, fit, posted, status_log
   ├─ jd.md · resume.md · cover-letter.md · notes.md
   └─ out/*.pdf                   # built PDFs
```

Every Application, a Lead included, is its own folder: the app lists the folders and reads
nothing else. `jobs/SHORTLIST.md`, `TRACKER.md`, `DISMISSED.md` and `INBOX.md` (in `jobs/` or the
root) are from an older Rolecall and are never read; `rolecall doctor` warns about them, and
`${CLAUDE_PLUGIN_ROOT}/scripts/migrate.py` converts them (see `<plugin>/README.md`).
`jobs/sweep-candidates.md` is the current Sweep's raw output, triaged into Leads by find-jobs.
`jobs/_archive/` holds retired files, locked and never read: editing them changes nothing.
`.previous/` beside a file holds the text a write replaced; the Owner can copy it back.

## Screens

The masthead has Today, Leads, Drafts and Pipeline, then Search all, then **More**: Stats,
Profile, Settings (and Undo).

| Screen | Shows and does |
| --- | --- |
| Today | what wants doing: closing soon, appointments (next steps), Follow-up due |
| Leads | Leads, with views for Dismissed and Filtered |
| Drafts | Drafts, with a Deadlines view |
| Pipeline | sent Applications: Applied, Interviewing, Offer, Closed (Rejected and Withdrawn), and Follow-up due |
| Search all | every Application, found by company, title or person |
| More › Stats | the funnel, Response rate, applied per week, By Track, Closure and Insights |
| More › Profile | the Contact, each Profile section and the CVs; each can be edited, and a built CV downloads here |
| More › Settings | Appearance, Search, Rules, Sources, Documents, Tracking, This machine, and Help |

On a list screen the queue is on the left and the chosen Application on the right: filter by
company or title, change the view, Track or sort, and use **Select** to act on several rows at
once. **Add** saves a Lead (Title and Company required; Fetch the ad fills in the rest from a
URL, and it warns before saving a likely duplicate). **Edit** changes the details, a next step
(a date and what it is) and a Person. **Move** changes the Status; **Dismiss** sets Dismissed;
**Undo** reverses the last change. Files open in the Owner's Editor and PDFs download. The app has
no keyboard shortcuts, no command palette and no Build button. It updates when files change;
Profile has a **Refresh** button and Settings a **Rescan** button that re-read the Workspace.

## Statuses

Lead → Draft → Applied → Interviewing → Offer, or Rejected, Withdrawn, Dismissed. The Owner moves
an Application; the only automatic move is Lead → Draft when its documents are built. Moving to
Applied only records that the Owner applied: Rolecall never sends anything. Dismissed keeps the
Application, restorable, and future Sweeps skip it. A Lead a Search rule removed (too old, over a
Source's applicant cap, a blocker in the ad) is Dismissed with its reason and listed under
Leads › **Filtered**; restore it with Move and no rule removes it again. A Lead with a posting
date shows its age, and warns as it nears the age limit.

**Deadlines** (Drafts › Deadlines) lists every Lead and Draft with a closing date, or a Lead
nearing the posting age limit, soonest first, then the passed ones, then those whose date was
unclear in the ad. A Lead or Draft shows its pay as an annual AUD estimate (flagged when a figure
looks mislabelled, such as $900 an hour), its contract term against the visa cap in Settings ›
Rules, whether it needs sponsorship, and "ad summary only" when `jd.md` is not the full ad. An
agency ad reads "AGL via Chandler Macleod". **Insights**, at the end of Stats, counts the gaps
listed across every `fit.md` and how many Applications each would unlock. **Follow-up due** is a
reminder on an Applied or Interviewing Application that has gone `follow_up_days` (default 14)
without a Status change and without the Owner recording that they followed up; it is not a
Status. The `draft-follow-up` skill writes `follow-up.md` and never sends. Once the Owner has
sent it, **Record Follow-up** stores `followed_up: YYYY-MM-DD` in `meta.yml`: the reminder clears
and comes back `follow_up_days` after that day, and Undo takes it back. A Status change restarts
the count too.

**Expected salary:** the Application shows what the Owner told that employer (`salary_expected`,
`salary_basis`, `salary_stated_as` in `meta.yml`, SCHEMA.md). There is no field for it on Edit:
the Owner tells the agent what they entered and `answer-questions` records it, using only their
own figures. `interview-prep` repeats it in `prep.md`.

**Documents** are the Resume and the Cover letter (no Cover letter when the Application is
Resume only), each written (`resume.md` has text) then built (its PDF in `out/`). A Draft's
`○ 2/4 ready` counts those steps; Ready means every needed PDF is built. The JD and Gaps are
inputs, not counted. The AI client writes and builds them (`write_document`, `build_documents`);
the app shows and downloads them. A Lead whose documents are built becomes a Draft.

## Settings

Workspace settings (Tracks, Search area, Search rules, Sources, the document limits) live in
`workspace.json`; **More › Settings** edits them, keeping the keys it does not know. **Rules**
sets the age limit for postings, the applicant cap per Source, how borderline labels such as
"1mo ago" are decided and the preferred contract length. **Sources** lists every place the Sweep
or the AI client searches; add, edit, turn off or check one there (a check records its access
status: works, 403, login wall or cloudflare, and makes one network request). A changed rule
removes nothing by itself: the `find-jobs` skill runs a dry run (`check_rules`) and asks before
dismissing. To hide a link on Application PDFs for a Track, edit `contactOmit` in
`workspace.json`, for example `"contactOmit": {"Analyst": ["GitHub"]}`.

Machine settings live in `~/.config/rolecall/config.toml`, outside the Workspace:

- the desktop app edits `theme`, `text_size`, `compact_rows`, `follow_up_days` and `editor`
  (Appearance, Tracking and This machine), and shows `workspace` without an edit button;
- `plugin` names the Plugin folder when the executable is not beside it;
- `harness`, `downloads`, `ascii` and `inherit_terminal` belong to the terminal app: the desktop
  app and the MCP server ignore them.

A terminal Editor such as `vi` cannot open from a browser; the Editor row says so. A GUI Editor
needs a wait flag, such as `code --wait`.

## Scripts

Python is needed only for the scripts that remain: `import_csv.py` (the `import-applications`
skill), `meta.py create`, `migrate.py` and `sync-github.py`. **They take no Workspace lock**: the
Owner should stop `rolecall serve` and any MCP client while one runs (`<plugin>/README.md`).
Building PDFs needs `pandoc` and `typst`, not Python.

## When something does not show

- **A new Lead is missing.** Check the Track and view filters, then Search all. Then compare the
  Workspace in `rolecall doctor` with where the skill wrote: the tools use the one `rolecall mcp`
  serves (`--dir`, else `config.toml`), and Plugin scripts use `--data` or `ROLECALL_WORKSPACE`,
  so a mismatch writes elsewhere. A warning about `SHORTLIST.md` means the AI client has old
  instructions.
- **The skills say the tools are not connected.** The MCP server is not added to that client, or
  `rolecall` is not on its `PATH`, or the binary is v0.7.x. See `docs/harnesses.md`.
- **The app changes live** when files under `jobs/` change; `workspace.json` and `profile/` are
  re-read when their screen opens, and Refresh (Profile) or Rescan (Settings) re-reads on request.
- **A row reads "Can't read …"**: its `meta.yml` is malformed; the row says the line and fix.
- **A write is refused with "changed since you opened this".** Another program, such as the AI
  client, changed the file first. Reopen the Application and try again; nothing was lost.
- **Builds fail on Contact**: the Profile is missing Name or Email (Profile warns).
- **The browser shows "Open the link rolecall printed in the terminal".** The address has no
  token, or the link is from an earlier run. Use the link the running `rolecall serve` printed.
