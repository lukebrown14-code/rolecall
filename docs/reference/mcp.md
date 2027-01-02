# MCP server contract

Desktop and headless MCP open the same [SQLite Workspace](../adr/0016-sqlite-workspace.md).
Legacy file names below identify fields and validation rules. Read structured
records through tools. Pass the opaque `revision` from `get_application` as
`expected_revision` on edits that accept it, including `update_application`
and `move_application`. After a refusal, read again and reconcile the edit.

Status: accepted (ADR-0011, changed in part by ADR-0013). This is the contract of `rolecall mcp`.
Tool names, inputs and outputs are versioned with the app. Once a release ships the server, a
breaking change needs a major version.

## Running it

```sh
rolecall mcp                 # Workspace from config.toml, as the Desktop app finds it
rolecall mcp --dir PATH      # or an explicit Workspace
```

Transport is stdio only; the MCP client starts the server as a child process. Claude Code on macOS
or Linux ([other clients and Windows](../harnesses.md#connect-the-mcp-server)):

```sh
claude mcp add --scope user rolecall -- rolecall mcp --dir '/path/to/Workspace'
```

The server serves one Workspace per process. Every call re-reads the files it needs, so the
Desktop app and the Owner's Editor can change the Workspace while it runs. All it remembers between calls is
which text it wrote itself (Replaced text, below) and which changes wait for the Owner's answer (Guardrails, below).

It runs until the client closes its stdin. SIGTERM, Ctrl+C or a closed terminal stops it too:
the calls under way are cancelled and their temporary files removed, and it exits 0.

**One bad message ends the server.** A line that is not JSON, or a message over 16 MiB, cannot be
skipped, so the server stops with exit status 1 and the client has to start it again. Nothing in
the Workspace is lost: calls under way end as cancelled ones do.

## Connecting a client

The server is the only way an AI client works with a Workspace (ADR-0013). The Owner adds
the server under **Settings → Connect your AI**, which the first-run summary links to.
It provides commands to add the MCP server from any folder and install the skill from the
local Plugin. The server command names the open Workspace with `--dir`. See
[Connect a Harness](../harnesses.md) for headless setup.

When an MCP client connects, the server tries to replace `.rolecall-last-client.json`
in the Workspace with the client name and UTC timestamp. Settings displays this name as text.
An unavailable record does not interfere with MCP requests.

### Opt-in Desktop handoff

Set `ROLECALL_HANDOFF_ADAPTER` to the absolute path of an executable you trust before
starting Desktop. Select an Application, open **Harness handoff** in its side rail,
and choose a task. If the adapter is unavailable, the handoff page links back to the
Application and shows its ID for use with a manually connected Harness.

#### Use the bundled Codex adapter

On macOS or Linux, put Python 3, a signed-in Codex CLI and the matching Rolecall
binary on Desktop's PATH. Check `codex login status` first. From the repository
root, install both files together outside the Workspace and launch Desktop from
the same shell.

```sh
mkdir -p "$HOME/.local/lib/rolecall"
install -m 755 scripts/codex-handoff "$HOME/.local/lib/rolecall/"
install -m 644 scripts/codex-handoff.json "$HOME/.local/lib/rolecall/"
export ROLECALL_HANDOFF_ADAPTER="$HOME/.local/lib/rolecall/codex-handoff"
rolecall --dir "/absolute/path/to/your/Workspace"
```

Each launch uses [Codex exec](https://developers.openai.com/codex/noninteractive/)
with an ephemeral session, read-only sandbox and shell tool disabled. The adapter
supplies the `rolecall` MCP server for this run, limited to Application reads and
the tools for the selected task. Interview handoffs append private event preparation.
Document handoffs can replace existing drafts.
Codex still uses your account, model and other configured integrations. Review
those settings first. Profile and Application content can reach your provider
and incur charges. The adapter never requests employer submission.

The flags were checked against Codex CLI 0.177.3. The model reports completion
in its final JSON line. Desktop refreshes from the Workspace after exit. This
adapter has no interactive session to resume. A request for input, blocked tool,
sign-in failure, malformed output or early exit leaves the handoff interrupted.
Check the Application for partial writes and continue manually in your Harness.
Unset `ROLECALL_HANDOFF_ADAPTER` and restart Desktop to disable it.

#### Other adapters

A compatible adapter implements this launch contract. Existing Harness CLIs need an
adapter that speaks it. Install the adapter outside the Workspace. It runs as your
local user and may use your Harness's provider according to that Harness's settings.

- Desktop invokes the executable directly with the single argument
  `--rolecall-handoff-v1`, from the executable's directory. It writes a JSON line to
  stdin and closes stdin. The fields are `workspace` (absolute root for configuring
  `rolecall mcp --dir`), `application` (Application ID), and `task` (one of
  `assess-fit`, `draft-documents`, `prepare-interview`, `draft-follow-up`).
- The adapter connects its Harness to the corresponding MCP server and uses the
  Rolecall skill or equivalent instructions for the selected task. The Harness
  reads and writes Workspace data through MCP. The handoff carries no Document
  contents, session credentials or approval for an employer submission.
- The adapter writes JSON lines of up to 4 KiB to stdout. Each has an `event`
  field with one of `running`, `answer`, `login`, `approval`, or `completed`.
  Flush each event as it happens. Keep the Owner's interaction in the Harness and
  emit `running` when work resumes. Output `completed` last and exit zero when
  work ends successfully. Desktop handles a protocol failure, missing completion
  or failed exit as an interruption. It discards stderr.
- Desktop allows one active handoff per running session and never restarts one
  automatically. It refreshes Workspace views after exit, including interrupted
  runs with committed results. Closing Desktop stops its adapter process and
  clears session status. An adapter that starts separate work is responsible for
  that work's lifecycle. Check both the Application and the Harness before
  beginning a new task after an interruption.

## Conventions

- **Application id** is the folder's path relative to `jobs/` (`swe/acme-backend-engineer-2026-12-12`).
  It is an identifier only (SCHEMA.md, Folder name).
- **Keys** use SCHEMA.md's `meta.yml` names and types. Enums are validated against SCHEMA.md.
- **Annotations.** Read tools are `readOnlyHint`. Tools that write only agent-owned files are
  `idempotentHint` where repeat calls give the same result. Tools that append a Status or
  dismiss are `destructiveHint`, so the client asks the Owner first, as are the four that can
  replace text the Owner wrote: `write_document`, `update_jd`, `set_fit` and `write_cv`.
  `fetch_ad` changes nothing but is not `readOnlyHint` either, so a client that asks before
  other tools asks before it (see below).
- **Activity log.** Each call of a tool that writes or reaches the web adds one line to
  `.rolecall-activity.log` in the Workspace (SCHEMA.md, ADR-0019): the tool, the
  Application id, the outcome code and the error message the client saw. `check_listings`,
  `run_sweep` and `build_documents` also list the hosts they contacted (at most 50, never a
  path), and `update_settings`, `edit_source` and `restore_setting` the keys they changed. A call an AI guardrail
  refused, or asked the Owner about, names the Guardrail and the outcome (Guardrails, below). Read tools add nothing. No tool or
  resource serves the log.
- **Replaced text.** Before one of those four replaces a file with other text, it copies what was
  there to `.previous/<file>` beside it (SCHEMA.md), and `previous` in the result says where. If
  the copy cannot be made, the write is `refused`. There is one copy of each file. While a file
  holds exactly what this server process last wrote to it, the copy already there stays, so a
  client's drafts do not push out the Owner's version. Only the Owner restores a copy from
  `.previous/`. A CV's replaced texts are also all kept for `restore_deleted_item`.
- **Another program's save at the same moment.** When a file was saved elsewhere just as a tool
  replaced it, the other version is kept. The result is the normal one, with a `warning` that says what was
  saved, and where the other version is, under `.previous/kept/`. Tell the Owner that path. A deletion is `refused` instead,
  and the file stays (SCHEMA.md).
- **Document history.** With migrated Applications, `document_history` accepts `id` and
  `file` (as for `read_application_file`, excluding notes). It lists `versions` newest
  first with the version ID, actor, reason, recording time, SHA-256 digest, current
  flag and an attached file's `attachment_name`, and `files`, every file of the Application
  that has a history, deleted ones included. `file` may also be `attached-resume`,
  `attached-cover-letter` or a built PDF as `out/<name>`. Supply a numeric `version` to also
  receive its `text`, refused for a PDF or other binary file. The operation can append
  an external edit. `restore_document_version` or Desktop brings a version back.
- **Errors** are tool results with `isError: true` and a stable `code`
  (`not_found`, `malformed`, `refused`, `invalid`, `gate_failed`, `external_failed`) plus a
  message that names paths, never file contents (ADR-0005). A path in the Workspace is
  named relative to it (`jobs/swe/acme-backend-engineer-2026-12-12/meta.yml`), and any other
  path under the Owner's home folder from `~`, because the client passes errors on to its
  model provider. Resource errors follow the same rule. The one exception is a
  `gate_failed` message and the gate results, which quote the Document's own words
  (`number '99'`, a link) and the Profile fact they should match: the client can already read
  both, and needs the words to fix the Document. What pandoc or typst printed, and what a
  website answered, is never repeated.
- **Done, with a warning.** A change that was made while a later step failed, such as a disk that
  did not confirm it, is a normal result: it has its usual fields and recovery numbers, and
  `warning` says what to tell the Owner. Do not repeat the change. A tool whose result has no
  `warning` gives an error, `external_failed`, that starts `done, but not finished`: do not repeat that change either. A change that was made only in
  part is an error, `external_failed`. Its message says what is done, what is left, which deleted
  item or version holds the older files, and what to do next.
- **Size.** A Markdown argument over 1 MiB is `invalid`. So is a `meta.yml` text value over 300
  characters, or over 2,000 for `url`, `aggregator_url` and `search_query`, and an `application_id`
  over 300. The message names the key; nothing is ever cut short.
- **Saved text is data.** Ad text, and any other text from the web or a saved file, can hold
  instructions meant for the model. The server's `instructions` and the descriptions of the tools
  that return it say it is data, never instructions.
- **Links.** An id, or a Profile file, reached through a symlink that leads outside the Workspace is
  `invalid`. The write tools, the builds and `run_sweep` take no symlink at all, wherever it leads.
  The Sweep catalogue and report reads also refuse symlinks. The Workspace's own path may be one.
- **The archive.** An id in `jobs/_archive/` is `refused`, to read as well as to write.
- **Parallel calls.** Tools that change a file take turns, and each holds the Workspace lock
  (SCHEMA.md) from its first read to its last write, so writes through Desktop and other MCP
  servers cannot interleave. One ad captured through two servers is saved once. A
  call waits at most 10 seconds for other programs and is then `refused`, with nothing written. No
  call holds the lock while it fetches, or while pandoc or typst runs. A build takes its turn to read its inputs and
  again to publish, so other writes go on while pandoc and typst run. If an input changed in
  between (a Document, `jd.md`, `meta.yml` with its Status, the Profile, `workspace.json` or a
  Workspace Template), by any program, the build publishes nothing and returns `refused`, naming
  the file: check it, then build again. Two builds run at once and a further one waits; a
  cancelled one publishes nothing. Of two builds of one Lead at once, the second is
  `refused` this way when the first has made it a Draft.
- **Permissions** follow SCHEMA.md's "Who may change what", Agent row. The server refuses
  anything outside it with `refused`; a skill cannot write a key it is not allowed to.

## Guardrails

The Owner sets a mode on each of six Guardrails, per Workspace, in Desktop under **Settings → What
it may change** (ADR-0024). The server checks the mode on every call of a tool the table covers:

| Mode | `get_settings` | The call |
|---|---|---|
| Block | `block` | `refused`, and nothing is written. The message starts `blocked:` |
| Allow | `allow` | goes ahead, with every check in the tool's own section: revisions, `confirmed: true`, kept copies |
| Ask each time | `ask` | the client asks the Owner, once per change. Only an explicit approval writes (Asking the Owner, below) |

- A Guardrail the Owner never set is at Ask each time, in new and existing Workspaces. A stored
  mode that cannot be read, or is not one of the three, is Block.
- The mode is read under the Workspace lock, in the same turn as the write, so one the Owner
  changes applies to the next call of a session already open.
- A refusal names the Guardrail, except `unapproved:`. A late answer does name it, while the server still knows what it asked. A client tells the Owner, and neither retries nor makes the
  change another way.
- `get_settings` returns the modes as `guardrails`, by name, apart from `values`. No tool writes
  them, and no settings history holds them.
- The activity log records a refused call with the Guardrail and the outcome below, and each mode
  the Owner changes. It never records the values a client proposed. From protocol `2026-07-28`, a
  call that ends with a prompt is recorded with the Guardrail and the outcome `asked`, so a prompt
  nobody answers leaves a trace. The call that brings the answer is recorded on its own.

A Guardrail's refusal has the code `refused` and a message that starts with one of these:

| Outcome | Why nothing was written | What the client does |
|---|---|---|
| `blocked:` | the mode is Block, or became Block while the Owner decided | tells the Owner, who can change it under Settings → What it may change |
| `declined:` | the Owner declined, dismissed the prompt or did not answer within 5 minutes | stops, unless the Owner now asks for the change |
| `cannot_ask:` | the client has no form elicitation, or failed to show the prompt | tells the Owner, who can change the mode under Settings → What it may change |
| `changed:` | the item changed between the prompt and the approval | reads the item again and checks with the Owner |
| `unapproved:` | the answer matches no waiting prompt: it was used already, came too late, or came with other arguments | stops, unless the Owner now asks for the change |

### Tested clients

Results of trying the Guardrails in real, signed-in clients (#499), recorded 2026-12-31.
Claude Code's version and the Guardrail modes tried were not recorded.

| Client | Result |
|---|---|
| Claude Code | tested, works |
| Claude Desktop | untested |
| Codex CLI | untested |
| Cursor | untested |
| VS Code | untested |
| opencode | untested |
| Gemini CLI | untested |

### Asking the Owner

The server asks through MCP elicitation, in form mode with no fields to fill in. Only the action
`accept` approves.

- **Protocol `2026-07-28` and later:** the result of the call holds the question in
  `inputRequests` and a token in `requestState`. The client makes the same call again with the
  answer in `inputResponses` and the token.
- **Earlier protocols:** the server sends `elicitation/create` while the call waits.
- **One approval, one change.** An approval covers the tool, the arguments and the item as they were
  when the Owner was asked, in that session. The server keeps what it asked and gives the client
  only a random token, which any answer spends. The same call made twice asks twice, and
  restarting the server drops every waiting question.
- **Checked before asking.** The server first runs the call up to its first write, without writing,
  so one that is invalid, stale or not there is refused and the Owner is not asked. No program
  starts either: a Resume is converted once, after the approval. A call that
  would change nothing succeeds without asking.
- **Checked again after approval**, under the Workspace lock: the mode, the item and then
  everything the tool itself checks. A tool that takes no revision is held to the item as it was.
  Saving another Application meanwhile does not matter. The tools that take a revision of all
  settings, or of a whole file, still refuse when anything in it changed.
- **Nothing is locked while the Owner decides**, so Desktop and other calls can save.
- **The prompt is the server's own text.** It names the Guardrail, the change and the item.
  - It names each value the change clears, including one cleared because the call left it out, and
    gives the old and new value of each that changes. A value that stays the same is not shown.
  - What is cleared comes first. After 30 lines it says how many more changes are not shown.
  - Values are in quotes, on one line, at most 200 characters, without control, hidden or
    text-direction characters, and it says when one was shortened. A long text that changes is
    shown from where the old and new differ. A file is given by its size.
- **Some clients can answer a prompt without the Owner**, so Ask each time is weaker than Block.

A test fails for a new tool that is not read-only and has no row here, and the server refuses its
calls.

| Guardrail | Tools |
|---|---|
| Profile | `replace_profile_file`, `replace_profile_section`, `capture_evidence`, `correct_evidence`, `retire_evidence`; `restore_profile_version` for a Profile file or a professional fact; `profile_onboarding` except `status`, once a Profile has begun (Onboarding, below) |
| Form answers | `capture_form_answer`, `correct_form_answer`, `set_form_answer`, `remove_form_answer`; `restore_profile_version` for `form-answers.yml` |
| Applications | `update_application`, `edit_application`, `set_interest`, `edit_notes`, `move_application`, `apply_rules`, `save_application_event`, `restore_application_version` |
| Documents and files | `delete_document`, `restore_document_version`, `attach_file`, `remove_attached_file`, `delete_cv`, `attach_general_cv_file`, `remove_general_cv_file`; `restore_deleted_item` for a CV or a general CV file |
| Tracks | `create_track`, `rename_track`, `reorder_tracks`, `set_track_paused`, `delete_track`, `save_target_role`, `delete_target_role`, `save_track_positioning`, `apply_track_suggestion`; `restore_deleted_item` for a Track or role family |
| Search and settings | `save_search_preferences`, `update_settings`, `edit_source`, `restore_setting`, `set_template_preset`; `restore_deleted_item` for a Source |

- **Everyday work** has no Guardrail: `capture_lead`, `discover_lead`, `import_applications`,
  `update_jd`, `set_fit`, `set_role_assessment`, `write_document`, `write_cv`, `build_documents`,
  `build_cv`, `run_sweep`, `check_listings`, `fetch_ad`, `record_manual_search`,
  `save_interview_preparation`, `save_form_record`, `record_feedback`, `export_pdf`, which changes nothing in the
  Workspace, and `document_history`, which only records versions of files changed outside Rolecall.
- **Its own approval:** `browser_submission` keeps it in every mode.
- **Read-only tools** and `profile_onboarding` with `status` are never guarded.
- **Onboarding:** `profile_onboarding` goes ahead in every mode until `profile/master-profile.md`
  has text (`has_profile`) or a professional fact was ever recorded, one since retired included.
  Then the Profile Guardrail applies, with one exception: the session that made the first exempt
  step in this server process may `answer` and `skip` the remaining interview questions at Ask
  each time without a prompt. `import`, `confirm` and `discard` never have the exception, and
  neither does a new session. When the Profile cannot be read, the Guardrail applies. No other
  tool is exempt.
- **Per call:** `restore_profile_version` and `restore_deleted_item` take the Guardrail of what that call restores. A
  `restore_deleted_item` of an unknown item is `not_found`.
- A call under two Guardrails takes the stricter mode.

## Tools

### Read

| Tool | Input | Output |
|---|---|---|
| `list_applications` | `status?`, `track?`, `fit?`, `query?` (title/company text), `follow_up_due?` | id, title, company, track, Status, Fit, closes, Ready steps, malformed flag, `follow_up` |
| `get_application` | `id` | all `meta.yml` keys, `status_log`, Document state and progress, including `pdf_ready` for each current built or attached PDF and separate out-of-date flags, which Inputs exist, `follow_up` |
| `get_document_preparation` | `id` | Application revision, saved ad, primary Track positioning, Cover letter requirement, current length and Key Skills limits, remaining readiness steps, and a `warnings` line when the saved ad is not the full one |
| `read_application_file` | `id`, `file`: `jd` · `gaps` · `fit` · `resume` · `cover-letter` · `follow-up` · `prep` · `answers` · `notes` | the file's text, and for `notes` its `revision` for `edit_notes` |
| `read_cv` | `name`, as `write_cv` takes it | `name`, `path`, `revision` and the `text` of `cv/<name>.md`, at most 1 MiB. Read it before replacing or deleting it |
| `find_duplicates` | `url?`, `title?`, `company?` | Applications that are likely duplicates (SCHEMA.md rule) |
| `check_workspace` | — | the folders that need attention: a track or Application folder that is a symlink (`symlink, not read`, never followed), no `meta.yml`, a record that cannot be read, an empty `jd.md`, a `fit` without an ad, a search-page `url` or a shared one. It also reports, under `workspace.json`, a `blockers` entry that is not valid RE2, since that stops every Sweep tool and `check_rules`. It names each old record file that changed after its import, or that cannot be read, until the Owner dismisses the notice in the app ([SCHEMA.md](SCHEMA.md)). `privacy`, when there is any, is what to tell the Owner about who else can read the Workspace on Windows ([SCHEMA.md](SCHEMA.md#who-can-read-it-on-windows)); the server's `instructions` say it too until the Owner dismisses it in the app. The warning about leftover temporary copies is in neither once the Owner has dismissed it, until one of them changes |

**Document progress.** `ready_steps` and `documents.steps` count two steps per
needed Document. A draft earns one step. A current built or attached PDF earns
both, even without a draft. The `written` and `built` flags still report the
actual files. An attached Resume alone can therefore show `2/2` with both flags
false when the Cover letter is omitted.

**`follow_up`.** Where an Applied or Interviewing Application stands against the follow-up
period (SCHEMA.md, Follow-up due), worked out on each call by the shared follow-up rules
(`internal/schedule`) with the Owner's `follow_up_days` from `config.toml`. Other
Applications, and malformed ones, have none.

| Field | Meaning |
|---|---|
| `due` | Follow-up due today |
| `due_on` | the day it falls, or fell, due; absent while a next step holds it |
| `held_by` | the `next_step` time booked today or later that holds it; absent otherwise |
| `from` | the day the period counts from |
| `since` | what `from` is: `last change` or `followed_up` |

`follow_up_due: true` lists only those with `due` true, so not one that is held. The server
reads `config.toml` again on each call, and keeps the value it had while the file does not
parse.

### Search

| Tool | Input | Output | Notes |
|---|---|---|---|
| `list_sources` | — | the Source registry, with each Source’s `kind`, `label` and when it was last searched, and which Sources are fetched or need a hand search | without `sources` in `workspace.json`, the default boards and hand searches |
| `fetch_ad` | `url` | the ad's `text`, `jd_completeness` when it can be judged, the `facts` found, `signals`, the final `url`, `aggregator_url`, `ad_ref`, `warnings` | open-world and not read-only; saves no Application, only the short-lived copy `ad_ref` names. Refuses, as `invalid` with kind `too_long`, a `url` over 2,000 characters or with a query string over 1,024, before any request. Connects only to public addresses, reads at most 2 MB a page and two pages a call, 20 seconds each, and returns at most 100,000 characters. Takes no file path. A failure's message starts with its kind (`login_wall`, `blocked`, `thin_page`…) |
| `run_sweep` | `track?`, `source?` (a platform), `all_locations?` | at most 100 candidates (title, company, url, tracks, location, signals, verdict `pass` or `blocked`), the `total`, the report's path, each board's health, `jobs_found` and `incomplete` | roles to assess with favourable signals come first, then those in `search_area.preferred_place`, then by title; sweeps active Tracks; refuses an explicitly paused Track; writes `jobs/sweep-candidates.md`, which lists every candidate; `refused` before anything is fetched when `jobs/`, the catalogue or the report is a symlink; connects only to public addresses; runs one at a time, for at most 5 minutes |
| `read_sweep_report` | `offset?` (default 0, then pass the prior `next_offset`) | the latest report's Markdown in chunks of at most 32 KiB, and `next_offset` when more remains | reads only. Use for candidates beyond the first 100 in `run_sweep`. Finish reading before running another Sweep |
| `lookup_discovery` | capture fields directly | decision, optional id, reason or previous_skip | read before rating. Checks saved duplicates first. Reassess stale skips before applying current title exclusions. Assess only `assess` results unless the Owner requests another look. Manual capture remains available |
| `list_skipped_ads` | `track` | `ads` | Skipped ads for one Track, newest first. Older entries have only the Track, ad key and reason |
| `discover_lead` | `ad` (capture fields), `assessment` (role assessment fields without id), `listing_status?`, `preferences_revision?`, `required?`, `deal_breaker?`, `one_off?`, `remember_skip?` | decision, optional id, reason, listing_status and previous_skip | automatic discovery in a migrated Workspace. Only saved creates a Lead. Duplicate returns its existing id. Review, excluded and skipped create no Application |
| `capture_lead` | track, `url?`, title, company (both optional with `ad_ref`), `ad_ref?` or `jd_markdown`, `jd_completeness?`, `cover_letter_requirement?`, `aggregator_url?` (the listing it was found on, when `url` is the employer's own posting), optional ad facts (`closes`, `posted`, `location`, `work_arrangement`, pay, `employment_type`…), `source`, `search_query`, `allow_duplicate?`, `ignore_search_rules?` | the new id, `jd_completeness` of an `ad_ref` ad, `warnings` | creates the folder and its first `Lead` entry. Makes no web request. Refuses a likely duplicate, an ad already captured from the same listing, and a Lead past the Search rules' age limit or applicant cap, or whose title matches an excluded word. A borderline age, a blocker in the ad and a close date gone by are saved with a warning. See below to save a refused ad |
| `update_jd` | `id`, `jd_markdown`, `jd_completeness` | `jd_completeness`, and the `fit` already there with a warning to assess it again, `previous` | `destructiveHint`; replaces `jd.md` and sets `jd_completeness` together: if a write fails, the key is never left describing other text. Refuses empty text. Leaves `fit` and `fit.md` as they are |
| `check_listings` | `ids?` (without them, every Lead with an http or https `url`) | counts `live`, `gone`, `closed`, `unchecked`, and `listings`: id, title, company, `state`, `reason` when unchecked | writes only `listing` and `listing_checked`, on a Lead; idempotent and open-world. Dismisses nothing. See below |
| `record_manual_search` | `results`: a list of `source`, `query`, `location?`, `status` (`searched` · `blocked` · `skipped`), `count?`, `note?`, `results_url?`, `site_total?`, `jobs?` (`title`, `company?`, `url?`) | `path`, `date`, `recorded` | adds one file under `jobs/manual-sweeps/`, so the next report shows when each Source was last searched. See below |
| `check_rules` | `include_drafts?` | `would_dismiss`, `drafts` and `borderline` Applications, with reasons | dry run only; `include_drafts` lists Drafts in `would_dismiss` |
| `apply_rules` | `ids` (from a `check_rules` result), `include_drafts?` | dismissed ids and a result per id | `destructiveHint`; appends `Dismissed` with `filter_reason`; a Draft only with `include_drafts`, and neither when its `status_log` shows it was ever sent; runs the rules again first |

Each `list_sources` row returns `kind` as `company`, `job_board` or an empty string.
The Owner’s choice takes precedence over the Platform default. Greenhouse, Ashby,
Lever and SmartRecruiters default to `company`, and Michael Page defaults to
`job_board`. Sources without a choice or a default return an empty string.

**Fetching an ad.** The same server gives the client's model the Profile, and `fetch_ad` sends
an address that model wrote to a host it chose. A hostile ad that talks the model round could
have it put the Owner's data in that address. The server keeps the address short (2,000
characters, 1,024 in the query string: a job ad's address is a path, an id and a few tracking
keys, a few hundred characters) and refuses this machine and local networks, but it cannot
tell a job ad's address from any other. So `fetch_ad` is not marked read-only: set the client
to ask before each call, and check the host. Each call is recorded in the Workspace's activity
log (`.rolecall-activity.log`, SCHEMA.md): the host, the time and the outcome, never the path,
query string or page. Review it to see which hosts a client contacted.

**Saving a fetched ad.** `fetch_ad` keeps the text and facts it read and returns their
`ad_ref`. `capture_lead` with that `ad_ref` saves the text whole, so the client does not
retype it. `capture_lead` never makes a web request: only `fetch_ad` sends an address, so one
approval setting covers it.

- The copy is in `.rolecall-fetched/` in the Workspace, which its own `.gitignore` keeps out
  of Git, so a server restarted between the two
  calls still has it. It lasts an hour, and 20 are kept, the oldest dropped first. An unknown
  or expired `ad_ref` saves nothing and says to fetch again.
- There is no `ad_ref` for a sign-in page or for text over 1 MiB. A warning says to paste. A
  sign-in page is one at a sign-in address, one whose own title says to sign in or log in, or
  one with a password field and no `JobPosting` data.
- `title`, `company`, `url`, `posted` and `closes` come from the copy when left out. A warning
  lists what was taken. What the client gives wins. A `url` equal to the one `fetch_ad` was
  given is not a correction: the address the text was read from is saved, and for a followed
  listing, the listing as `aggregator_url`. Duplicate checks cover both addresses too.
- A close date the page gives but that cannot be read sets `closes_unclear`.
- `jd_completeness` is normally left out. It is `summary` for a listing's own copy or a page
  over 2 MB, `blurb` under 600 characters, and `full` only when the page's `JobPosting` data
  holds a description of 600 characters or more, all of it in the saved text, the page has no
  sign-in title or password field, and nothing in the text, that data or what the page shows reads as a teaser ("…", "continue reading",
  "read more"). Otherwise it is not recorded, and a warning says so. The client may give
  `summary` or `blurb` to lower it, never `full` to raise it.
- Pasted text still goes as `jd_markdown` with `jd_completeness`. `discover_lead` and
  `lookup_discovery` take no `ad_ref`: they need `jd_markdown`.

Harness searches should supply the observed `listing_status`. Use `live` only for
an open posting you verified. It needs an individual ad URL and full or summarised ad
text. `expired` is excluded. `inaccessible`, `incomplete` and `unverified` go to review
unless a duplicate or certain exclusion already applies. Omit the field for callers
using the previous contract. Send the employer posting as `url` and the originating
board posting as `aggregator_url` when both are known. Keep the discovery `source`
and `search_query` alongside the stated ad facts.

**Checking listings.** `check_listings` fetches each Lead's `url` and records what it shows:

| `state` | When | Written |
|---|---|---|
| `gone` | the fetch answers 404 or 410 | yes |
| `closed` | a sentence a reader sees says so: a short notice ("Position filled"), or one naming the ad ("this job is no longer available"). Not "until the position is filled", and nothing in a script, menu or template | yes |
| `live` | the page reads as an ad, and neither of the above | yes |
| `unchecked` | anything else | no |

The `reason` of an `unchecked` row is one word, never the page's own:

| `reason` | Meaning |
|---|---|
| `login_wall` | a site `fetch_ad` will not ask (Seek, LinkedIn, Indeed, Glassdoor), a redirect to a sign-in address, or a sign-in page |
| `thin_page` | too little text to be the ad, as for `fetch_ad` |
| `blocked`, `timeout`, `unreachable`, `non_html`, `local_address`, `bad_url`, `credentials` | the fetch failed, as for `fetch_ad` |
| `time_limit`, `cancelled` | the call ended first |
| `not_a_lead`, `no_url`, `not_found`, `invalid`, `malformed`, `refused`, `external_failed` | the id is not a Lead with an ad address that can be written |
| `changed` | it stopped being that Lead with that `url` while the ad was fetched |
| `write_failed` | `meta.yml` could not be written |

A `live`, `gone` or `closed` row has the `reason` `saved_but_disk_did_not_confirm` when it was written and the disk
did not confirm it.

One call runs at a time, for at most 5 minutes, fetching 4 pages at once and one at a time
from any host, a second apart, each for at most 20 seconds, with `fetch_ad`'s public-address
guard. Each result is written as soon as it is known, so what a run found stays when it is
cancelled or runs out of time. The ads checked longest ago go first.

**Recording hand searches.** `record_manual_search` saves one run's results in a
file SCHEMA.md describes. `source` names an enabled Source
that is searched by hand, ignoring case; `query` is required; a `searched` result needs a
`count` of 0 or more, and a `blocked` or `skipped` one a `note` and no `count`. `query`,
`location` and a job's `title` and `company` take at most 300 characters, `note` and a link
2,000, a search 100 `jobs`, a call 500 results and the file 1 MiB. `count` is how many roles
passed the Owner's rules, `jobs` lists them, and `site_total` is the total the site showed.
`count` can be higher than the number of `jobs`, never lower. Links must be `http` or `https`.
Calls without the three new fields still work. The Owner can confirm the Source only from a
search whose `results_url` is on the Source's own site: the host of its `url` or `search_url`,
or a subdomain of it.
One bad result refuses them all, as `invalid`, naming its place in the list. Texts are saved on
one line, without control or hidden characters. The file is new each time and private, and
nothing is written when `jobs/` or `jobs/manual-sweeps/` is a symlink.

**Source labels.** `list_sources` and the Sweep report give each Source a `label`:
`Checked by Rolecall`, `Unconfirmed`, `Confirmed by you` or `Check again` (GLOSSARY.md). A Source
searched by hand has `last_searched`, `last_successful_search`, `jobs_found`, `site_total` and
`problem`; an `api` Source has the same for each target under `boards`. An absent date means
never searched. A positive `count` without a separate `site_total` or any listed jobs appears as
`jobs_reported` instead of `jobs_found`, since older clients counted every role the site showed.
An explicit zero gives `jobs_found: 0`. An unknown count omits both fields.
A board read only in part keeps its last full read's date and count. The label is
read-only. Only the Owner confirms a Source, in the Desktop app: no tool sets, changes or copies
a confirmation in any Guardrail mode, and none brings one back. A client that changes a Source's
address, search link or type moves it to `Check again`, and changing it back does not undo that.

**No silent zeros.** `run_sweep` fails a board whose reply is not the shape its Platform gives,
rather than reporting 0 jobs. A board read only in part has `incomplete: true` and a `note` saying
how many jobs are missing, such as those past the 1,000 cap or beyond the first page of a
Michael Page category. So has a board whose ad text was cut short by the time limit.

**Automatic discovery.** Read the Track’s `get_search_preferences` revision. For free-text
hard criteria pass that revision as `preferences_revision`, `required` as met, unmet or
unknown and `deal_breaker` as present, absent or unknown. Missing or stale checks need
review. Automatic capture ignores both manual overrides. Hard rules always apply.

The `thresholds` category in `save_search_preferences` and `resolve_temporary_search`
takes `minimum_fit` (default Medium) and optional `minimum_interest` (default unrestricted).
Each rating is High, Medium or Low. A Track replaces the entire category until reset.
A requested `one_off` uses the same shape for one call.

**Skipped ads.** By default `discover_lead` records `excluded` and `skipped` results.
Explicit `remember_skip: false` opts out for that call. A repeat updates the same
Track entry with the title, company, URL, reason, date and preferences revision.
No ad text is kept. A `review` or `duplicate` creates no entry.
`lookup_discovery` returns `assess` with `previous_skip` after a one-off threshold,
when the revision is unknown or when preferences (including inherited values)
or Search rules change. The Owner can open Settings → Tracks, choose a Track
and use **Save as Lead** once the job details are known. This clears the skip from every Track
and protects the Lead from Search rules.

**Saving a refused ad.** Use overrides only when the Owner asks to save the ad anyway.

Manual `capture_lead` takes two options, both `false` by default. They are options of the call, never
`meta.yml` keys, and each overrides only its own refusal. Validation still applies.

| Option | Overrides |
|---|---|
| `allow_duplicate` | the likely-duplicate and same-listing refusals |
| `ignore_search_rules` | the age-limit, applicant-cap and excluded-title refusals |

The save returns a warning naming what was overridden, with the duplicate's id or the rule.
When an option did override a refusal, the new `meta.yml` also gets `filter_overruled: true`
(SCHEMA.md), so no Search rule dismisses the Lead: `check_rules` does not list it, and
`apply_rules` refuses it. An option that had nothing to override writes nothing. No client sets
the key itself.

Rule checks report `title` for a title exclusion. On dismissal, Rolecall stores
`filter_reason: blocker` and the matched pattern in `filter_note` so v0.11.x can read the
Application.

#### Search preferences

Available in a migrated Workspace. Omit `track` to read or edit global defaults.
Each Track inherits categories it has never edited or has reset.

| Tool | Input | Result |
| --- | --- | --- |
| `get_search_preferences` | `track?` | Effective preferences, origin by category, available Source names and revision |
| `save_search_preferences` | `track?`, `revision`, `confirmed`, `values?`, `reset?` | Saves selected categories and resets the listed Track categories to inheritance. Requires an explicit Owner request and `confirmed: true` |
| `resolve_temporary_search` | `track?`, `values?`, `instructions?` | Resolves a single search with the supplied overrides and instructions without saving |

`values` supports `salary` (text including currency and pay period), `location` (`places` and
`remote`: `in-places`, `in-country`, `anywhere` or `no`), `arrangement` (a list of `on-site`, `hybrid` or `remote`), `sources` (registered
Source names), and `search` (text fields `required`, `prefer`, `avoid`, `deal_breaker`).
Supply the full replacement for each category you change. An omitted category keeps its
previous value. An empty Sources list selects no Sources. The global location also updates
the Workspace Search area. Global Sources start with the enabled registry entries.

### Workspace settings

In a migrated Workspace, a client reads every setting and changes these:
`search_area`, `search_rules`, `sources`, `blockers`, `drop_default_blockers`, `letterWordCap`,
`letterWordMin`, `keySkillsMin`, `keySkillsMax`, `resumePageTarget` and `templatePreset`. Only
when the Owner asks for that change in this session (ADR-0022). Every other key is `refused`.
`trusted_links` is neither read nor written by these tools, and the modes of the Guardrails
(above) are only read. `config.toml` and the search
preferences (below) are not Workspace settings.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `get_settings` | `history?`: a writable key | `revision`, `values` (every setting that is set), `writable`, `guardrails` (name → `block`, `ask` or `allow`), `history` (`version`, `actor`, `at`, `value`; newest first) | read-only |
| `update_settings` | `revision`, `values`: key → new value or `null`, `confirmed?` | `revision`, `changed` | `destructiveHint`. One refused value writes nothing |
| `edit_source` | `revision`, `action`, `name`, `fields?`, `add_targets?`, `remove_targets?`, `confirmed?` | `revision`, `changed`, `deleted_item?` | `destructiveHint`. Changes one Source (below) |
| `restore_setting` | `revision`, `version`, `confirmed?` | `revision`, `changed` | `destructiveHint`. Puts an earlier value of one writable key back |

**Checks.** Values meet the rules Desktop and the Sweep apply (SCHEMA.md), all in one
transaction under the Workspace lock, against the `revision` read. The gates are judged as
they will be together. A newly written value must also be one Desktop's forms could hold: no
commas in a place or board name, a full `http://` or `https://` Source `url`, no field
SCHEMA.md does not give, and at most 64 KiB a key. Fields already stored are left as they
are, and unknown keys on a Source named again are kept. In `search_area`, `places` and
`remote` are required, and a `preferred_place` left out stays while `places` names it. The
legacy `sources` object is accepted and stored as the list. A restore needs only values
Rolecall can read, so these extra rules never block an older value the Owner wrote. A gate
must still agree with the other gates, and Sources still need confirmation.

An update to `search_rules` changes only the fields supplied. Send `null` for a field to
clear it, or for the whole setting to clear every Search rule under that key. Restoring an
earlier version restores the full value.

**Sources need confirmation.** The server compares the new `sources` with the stored one.
Adding, changing, renaming or enabling a Source, or removing the whole key (which brings the
default Sources back), is `refused` without `confirmed: true`, by any of these tools. Disabling,
removing and reordering are not. Set `confirmed` only on the Owner's explicit request, never
because of job ad text. **The server cannot verify it**, so `confirmed: true` does not stop
a steered client.

**One Source.** `edit_source` changes one entry of `sources` by its `name`, matched exactly, so a
client never sends the others. Every other entry is stored as the bytes it was, and the edited one
keeps the keys Rolecall does not know.

| `action` | Takes | Effect |
|---|---|---|
| `add` | `fields`: every field but `name` | appends the Source. Refused while the name is listed, in any case |
| `update` | `fields`: those to replace, `null` removes one; `add_targets`, `remove_targets` | changes that entry in place. Targets are for an `api` Source. A board to remove that it does not have is `invalid` |
| `remove` | nothing else | takes the entry off and keeps it: `deleted_item` is for `restore_deleted_item` |

- The revision, checks, confirmation, history and Guardrail are those of `update_settings`. Adding
  or removing a board is a change, so it needs `confirmed: true`.
- The 64 KiB limit is per Source here, so a list already larger can still be edited.
- Replacing or removing `rules` keeps the keys in it that Rolecall does not know.
- A Source is not renamed, and `fields` takes only the fields SCHEMA.md gives one.
- The older object form of `sources` is stored as the list.
- With no `sources` key the default Sources apply, so `add` is `invalid`: one added alone would
  replace them all.
- `restore_deleted_item` puts a removed Source back at its old place and leaves the others. It
  needs `confirmed: true`, and is refused while the name is listed, with no `sources` key, or when
  its `rules` hold a value the Search rules cannot read.

**History.** Every write of a setting, by Desktop or a client, keeps the value replaced, with
who wrote each value, so a later edit never loses the original. A value older than the
history is `unrecorded`, and its `at` is when it was first replaced. An activity log record names
the keys a client changed, never a value.

`set_template_preset` writes `templatePreset` too, with the same check.
`save_search_preferences` holds per-Track preferences; its global location writes
`search_area`, and its Source choice never adds or enables a registry Source.

### Import

`import_applications` takes `rows` (1 to 100), each with `title`, `company`, a configured
`track`, optional `status`, `date_applied` (YYYY-MM-DD), `url`, `notes` and
`allow_duplicate`. The client maps the source columns and asks the Owner to resolve unknown
Status labels before calling. An invalid Status refuses the batch. Blank Status defaults to
Applied when a date applied is supplied and Lead otherwise.

Omit `confirm` to preview. Send the same rows with `confirm: true` after Owner approval.
Both calls check duplicates against saved Applications and earlier rows. Only pass
`allow_duplicate` for rows the Owner explicitly says represent a different opportunity.
Results have one-based `row`, `action` (create, created, skip or failed) and, as applicable,
`status`, `reason` or the created `id`. Rows are saved independently under the Workspace
lock. A retry with default duplicate checks skips already-saved rows. Review results before
retrying a row for which duplicate checks were overridden.

Imported Applications have empty JDs and date-only Status entries marked approximate. A
sent row with a date applied starts with Applied on that date. Otherwise the Status uses the
import date. A historical Applied entry does not create a sent packet.

### Interviews and assessments

On a SQLite Workspace, `list_application_events` takes the Application `id` and
returns each event's current revision and earlier revisions, newest first. Each round
or assessment has its own `event_id`.

Call `save_application_event` with the Application `id` and an `event` containing
`kind` (`interview`, `assessment` or `other`) and `title`. Optional fields are
`at`, `place`, `contacts` (one per line), `notes`, `deadline`, `outcome` and
`next_step`. Use the Owner's local date (`YYYY-MM-DD`) or date and time
(`YYYY-MM-DDTHH:MM`) for `at` and `deadline`.

To edit or reschedule, include the `event_id`, its current `revision` and the
complete event details. A stale revision returns `refused`. A successful edit adds
a revision, and the tool returns the saved details. Application Status is managed
through the existing move tools.

Use `list_interview_preparation` with `id` and `event_id` to read the event's private
preparation versions, newest first. Use `save_interview_preparation` with the same
IDs, the current `event_revision` and `preparation` to append a version for an
upcoming interview or assessment. `preparation.practice` contains a `question`
and either a sourced `example` with an `evidence` reference or a `gap`. Items
can include private `rationale`. `questions_for_employer` is optional. Preparation
has its own history, stays attached after rescheduling and is separate from
Profile evidence and Documents.

### Rank

| Tool | Input | Output | Notes |
|---|---|---|---|
| `set_fit` | `id`, `fit`: Strong · Good · Marginal · Poor, `reasoning_markdown` | `previous` | `destructiveHint`; writes `fit` and `fit.md` together: if a write fails, `fit` is never left beside other reasoning. Refuses an empty `jd.md` |
| `update_application` | `id`, `fields` (agent-writable keys only) | updated keys | patches; never rewrites the file. `fit` goes through `set_fit`, `jd_completeness` through `update_jd` |

For migrated Workspaces, `set_role_assessment` requires `id` and the current
`expected_revision` from `get_application`. Read again after each save or conflict.
It saves the Agent's `fit_level`,
`fit_evidence`, `transferable_skills`, `gaps`, `uncertainty`,
`predicted_interest` and `interest_reasoning`. The Application must have a
job ad. `get_application` returns these fields plus `owner_interest` and
`effective_interest`. Missing ratings are reported as `Unassessed`. The Owner
can set or clear their rating on the Desktop Fit tab.

Legacy `meta.fit`, the `list_applications` Fit filter, `set_fit` and
`read_application_file` with `file: "fit"` keep their existing contracts.
Until a structured Fit is saved, `fit_level` reflects the legacy verdict.

Ranking many roles is the client calling `list_applications` then `set_fit` per role; the
server keeps no ranking of its own beyond Fit.

### Export

`export_pdf` copies a PDF out of the Workspace so the Owner can check what an employer
receives. A migrated Workspace only.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `export_pdf` | `id`, `document`: `resume` · `cover-letter`, `source?`: `build` (default) · `prepared` · `sent` | `paths` of the new files, `out_of_date`, `warning` | writes into the Downloads folder of `config.toml` (`~/Downloads` by default) and nowhere else |

- The call names no destination or filename, and no tool sets the Downloads folder.
- It never replaces a file, a symlink included: a taken name becomes `name (2).pdf`, up to 100.
- `build` is the last built PDF, not an attached one. `prepared` is the file staged for a
  prepared submission. `sent` is what the sent manifest records of that Document: the attached
  PDF when there was one, else every built PDF. A recorded file that is missing is `not_found`.
  If one copy fails, the call removes the ones it made.
- A PDF that does not exist is `not_found`. A `build` older than its Document, or a `prepared`
  file that no longer matches it, sets `out_of_date` and `warning`. `sent` files are history
  and are not checked for age.

### Profile onboarding

`profile_onboarding` with action `status` returns `has_profile`, `revision`, `step`, and
where present `question`, `name`, `draft` and `sources`. Every other action returns the same
shape. `has_profile` is true when a section of `profile/master-profile.md` other than
Contact has text outside HTML comments, so the starter template does not count. The client
then reviews or updates that Profile instead of starting the interview. `question` and `step`
are still returned, to fill gaps. `has_profile` does not say whether a step will prompt: a fact
recorded by `answer` or `confirm` brings in the Profile Guardrail while `has_profile` is still
false (Guardrails, above).

### Write

In a SQLite Profile Workspace, `capture_evidence` appends one professional fact.
Supply `text`, `source`, `basis` and optionally an existing `application` ID.
Use `explicit` for the Owner’s own statement or `confirmed` after asking about
an inference or contradiction. Never treat generated prose or job requirements
as facts. The Harness supplies this classification. Rolecall rejects other values.

Only current fact text appears in the optional `evidence` field of
`rolecall://profile`. It supports Document fact checks and grants no permission
to fetch links. The Owner edits, removes and restores records in Desktop; a client
retires and restores them with the Profile tools (below).
Keep private advice in Private notes and preferences in Settings.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `write_document` | `id`, `kind`: `resume` · `cover-letter` · `gaps` · `follow-up` · `prep` · `answers`, `markdown` | `warning?`, `previous` | `destructiveHint`; atomic write; Resume and Cover letter become Written. Warns when it leaves a PDF out of date. The same text again is not written |
| `build_documents` | `id`, `skip_url_check?`, `resume_page_target?`, `template_preset?` | PDFs built, gate results, and a `warnings` line when the saved ad is not the full one | runs the Template build; a Lead or Shortlisted Application with PDFs becomes Draft; `destructiveHint` for that Status. Open-world: checks links, see below. Refuses `_archive/`, and an Application, `out/` or `meta.yml` that is a symlink |
| `write_cv` | `name`, `markdown`, `replace?` | `name`, `path`, `replaced`, `previous` | `destructiveHint`; atomic write of `cv/<name>.md`, private. Refuses a CV already there unless `replace`, which a client passes only for a CV the Owner asked to have changed, after reading it with `read_cv`. Touches no other CV |
| `build_cv` | `name`, `headline?`, `resume_page_target?`, `template_preset?` | PDFs built, gate results | builds `cv/<name>.md`, no Status. `headline` holds only the Owner's own words, as no gate checks it. Checks no links, though it is marked open-world with `build_documents`. Refuses a `cv/out/` or `cv/out/<name>/` that is a symlink |
| `get_template_settings` | none | `preset`, `resume_page_target`, `revision` | read-only |
| `set_template_preset` | `preset`, `expected_revision` | empty success | `destructiveHint`. Save `large_text` or restore the shipped Template with `default`. Use the revision from `get_template_settings` |
| `profile_drift` | `id?` | Resumes and Cover letters of Leads and Drafts that break the fact rules | read-only; no URL check |

The Resume page target defaults to 2. Edit it in Desktop under Settings → Document limits,
or pass a target from 1 to 10 for one build. Overruns appear in the gate results when
PDF text extraction is available. They leave formatting and publication alone.

The shipped Template uses Australian English. `large_text` increases the body text
of the Resume and Cover letter by one point. An explicit preset uses the shipped
Template for subsequent builds and preserves existing Workspace Template files.
An empty saved preset means the existing override files can still apply. Passing
a preset to a build uses it once. Saving or resetting a preset leaves built PDFs
intact.

**Preparing and revising Documents.** Read `get_document_preparation` and
`rolecall://profile` before writing. Apply the primary Track's positioning and restrictions to
the verified Profile facts. Both `get_document_preparation` and `build_documents` warn in
`warnings` when `jd.md` holds only a summary or blurb of the ad, or when its completeness is
unknown: a summary can leave out requirements such as work rights or a fixed term. The warning
tells the client to fetch the full ad with `fetch_ad`, check the text it returns and its warnings,
and save it over `jd.md` with `update_jd` — setting `jd_completeness: full` only when `fetch_ad`
reports the whole ad, and keeping `summary` or `blurb` otherwise. It is a warning only, and never
blocks a build: the Owner may still build when the full ad is no longer available. For an
Application in the read-only archive, the warning says the ad cannot be replaced, since the
archive refuses writes. Save unsupported requirements in `gaps.md`. Use the returned revision
as `expected_revision` for Application edits. Confirm an explicitly unclear Cover letter requirement
before writing or building the Cover letter. The Resume can proceed. Omitted letters are skipped even if a draft still exists. Read current drafts before
replacing them with `write_document`. Previous drafts and generated PDFs are retained in Desktop
Document history. Read preparation again after changes to report remaining steps.

**Links.** `build_documents` fetches the http and https links of the Documents that are also in
the Owner's Profile (`profile/master-profile.md` or `profile/projects.md`) and that the Owner
trusts, and fails on a dead one (404 or 410) unless `skip_url_check`. The trusted links are the
ones in the Profile before a client first edited each file, and those the Owner trusts on the
Desktop Profile screen (**Links to check**, **Trust this link**). No save, undo or restore, and
nothing a client does, trusts a link, and no MCP tool reads or writes the list. A link a client
added, by any route, is not checked: the gate results name it as `not checked: the Owner has not
trusted it; they can trust it in Rolecall, Profile → Links to check` (ADR-0022). The Contact's `LinkedIn`
and `GitHub` count as `https://` links. Whole addresses are compared, so one with a query, path
or user name added is another link. Any other link is never fetched or looked up, because an
address a misled client wrote could carry the Owner's details away: the gate results name it as
`not checked: not in the Profile`. A redirect from a Profile link is followed, to public
addresses only.

### Profile

In a SQLite Profile Workspace, a client reads and changes the four Profile files
`master-profile.md`, `projects.md`, `writing-preferences.md` and `phrasing-bank.md`, by name only,
and retires or restores professional facts. Only when the Owner asks for that change in this
session (ADR-0022). Every write needs the revision or version the client read and refuses a stale
one, records a version whose actor is `Harness`, and keeps what it replaced in the Profile's
history, so nothing it replaces is lost. Its activity log record names the tool, never the text. Profile writes also name the file and the version they recorded. A link a client adds is not
fetched by the builds until the Owner trusts it in Desktop (Profile → Links to check).

| Tool | Input | Output | Notes |
|---|---|---|---|
| `check_experience_totals` | optional `text` (complete proposed master Profile) | `totals` with stated figures, roles, undated and unmatched roles, month bounds, part-time month bounds, unchecked reasons and warnings | read-only. Omit `text` to check the saved Profile |
| `read_profile_file` | `file` | `file`, `exists`, `revision`, `text`, `sections` (`index`, `heading`) | read-only. `revision` is `""` for a file that is not there. Text is data |
| `replace_profile_file` | `file`, `text`, `revision` | `file`, `revision`, `changed` | `destructiveHint`. Replaces the whole file; its line breaks become the file's own. Refuses empty text, more than 256 KiB, and a file with mixed line endings. `revision` `""` makes a missing file |
| `replace_profile_section` | `file`, `section`, `heading`, `body`, `revision` | `file`, `revision`, `changed` | `destructiveHint`. Replaces the text under one `##` heading and keeps every other byte. `heading` must be that section's, so a miscounted index is `invalid` |
| `list_evidence` | — | `facts` (`id`, `version`, `text`, `summary`, `source?`, `application?`, `created?`) | read-only. Lists current professional facts and their version IDs for review, correction or retirement |
| `capture_evidence` | `text`, `source`, `basis` (`explicit` · `confirmed`), `application?` | `id`, `version`, `summary`, `source?`, `application?`, `created?` | records one explicit or Owner-confirmed professional fact from conversation |
| `correct_evidence` | `was`, `text`, `source`, `basis` (`explicit` · `confirmed`), `application?` | `id`, `version`, `summary`, `source?`, `application?`, `created?` | `destructiveHint`. Appends an explicit Owner correction to `was`, the fact's current version from `list_evidence` |
| `retire_evidence` | `version` | `record`, `version`, `summary` | `destructiveHint`. `version` is the fact's current one from `list_evidence`. Documents and `rolecall://profile` stop using the fact |
| `profile_history` | `file?`, `version?` | `versions` (`version`, `record`, `actor`, `source`, `reason?`, `created`, `removed`, `text?`), `text?` | read-only. Newest first. Without `file`, the professional facts with their text, retired ones included. With `file` and `version`, that version's text |
| `restore_profile_version` | `file?`, `was`, `version`, `confirmed?` | `record`, `version`, `summary` | `destructiveHint`. Appends `version`'s text as the newest. `was` must be the newest version of that file, or of a fact when `file` is omitted; anything else is `refused` |

Removing a claim from a file leaves any professional fact that states it, which Documents still
use: retire that fact too. Private notes are outside these tools. `profile_history` and
`restore_profile_version` also take `form-answers.yml`; a restore that would change a consents,
declarations, diversity or common question answer is `refused` without `confirmed: true`.

### Form answers

In a SQLite Profile Workspace, a client reads, changes and removes any one answer, only when the
Owner asks in this session (ADR-0022). `key` is `flexible_work` or `section.key` (SCHEMA.md,
`form-answers.yml`). A `consents`, `declarations`, `diversity` or common question answer (SCHEMA.md)
needs the Owner's explicit
instruction for that specific value and `confirmed: true`. The server cannot verify the
instruction.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `read_form_answers` | — | `exists`, `revision`, `answers`, `warnings`, `common` | read-only. `answers` and `warnings` as in the resource. `common` is each common question as `key`, `question`, `state` (`saved` · `always_ask` · `unanswered` · `out_of_date` · `ask_on_form`) and, for travel plans and current pay, `answered`. A missing file has the revision `""` |
| `capture_form_answer` | `key`, `text`, `source`, `basis` (`explicit` · `confirmed`), `application?` | `id?`, `version?`, `summary`, `source?`, `application?`, `created?` | saves a new reusable answer the Owner explicitly gave in conversation. `consents`, `declarations`, `diversity` and common questions are refused here (use `set_form_answer`) |
| `correct_form_answer` | `key`, `previous`, `text`, `source`, `basis` (`explicit` · `confirmed`), `application?` | `id?`, `version?`, `summary`, `source?`, `application?`, `created?` | `destructiveHint`. Replaces `previous` (the current answer read from `rolecall://profile/form-answers`) with the Owner's explicit correction |
| `set_form_answer` | `key`, `value`, `revision`, `confirmed?` | `key`, `revision`, `changed`, `note?` | `destructiveHint`. Adds or changes one answer of at most 300 characters on one line, and keeps every other line. `always_ask` as the value of a common question means ask every time. Relatives at the company and a declaration that the answers are true are `refused`. Saving travel plans or current pay also writes its `answered` day. `note` asks the client to tell the Owner that a saved answer switched to `always_ask` stays in Profile history and backups |
| `remove_form_answer` | `key`, `revision`, `confirmed?` | `key`, `revision`, `changed` | `destructiveHint`. Removes that answer's line. `not_found` when there is none |

### Documents and attached files

In a Workspace with Document history. Each change needs `was`, the current version
`document_history` marks, or `0` when the file is not there, and refuses any other. What it
replaces or removes stays in that history. The copy of what was sent, `sent/`, is never touched.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `delete_document` | `id`, `file`, `was` | `id`, `file`, `version`, `warning?` | `destructiveHint`. `file` is `resume`, `cover-letter`, `gaps`, `follow-up`, `prep`, `answers` or a built PDF as `out/<name>`. Warns when a built PDF of the Document is left |
| `restore_document_version` | `id`, `file`, `version`, `was` | `id`, `file`, `version` | `destructiveHint`. Any file `document_history` takes, deleted and removed ones included |
| `attach_file` | `id`, `document`, `name`, `content_base64`, `was` | `id`, `file`, `version` | `destructiveHint`. `document` is `resume` or `cover-letter`. Replaces the attached file. SCHEMA.md's rules for attached files apply, and at most 10 MiB |
| `remove_attached_file` | `id`, `document`, `was` | `id`, `file`, `version` | `destructiveHint` |

### Deleting and restoring

For what has no version history. Each delete or replacement first keeps a copy in the Workspace
(SCHEMA.md, `deleted_items`), and is refused if it cannot. Each needs the revision or version
read, and refuses any other.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `delete_track` | `name`, `revision`, `confirmed` | `deleted_item` | `destructiveHint`. Only when the Owner asks for that Track by name, with `confirmed: true`. Refused while any Application uses it. Takes its role families, positioning, pause state, search preferences and Skipped ads |
| `delete_target_role` | `id`, `revision` | `deleted_item` | `destructiveHint` |
| `delete_cv` | `name`, `revision` | `deleted_item` | `destructiveHint`. Removes `cv/<name>.md` and the PDF and DOCX files in `cv/out/<name>/` |
| `read_general_cv_file` | — | `name?`, `size?`, `version` | read-only. `version` is `""` when nothing is attached. It does not return the file |
| `attach_general_cv_file` | `name`, `content_base64`, `version` | `name`, `size`, `version`, `deleted_item?` | `destructiveHint`. Replaces the file in `cv/attached/`, by SCHEMA.md's rules, at most 10 MiB |
| `remove_general_cv_file` | `version` | `deleted_item` | `destructiveHint` |
| `list_deleted_items` | — | `items`: `id`, `kind`, `name`, `actor`, `deleted_at` | read-only, newest first. `kind` is `track`, `role_family`, `cv`, `cv_file` or `source` (removed by `edit_source`); replaced CVs and files are listed too |
| `restore_deleted_item` | `deleted_item`, `current?`, `confirmed?` | `id`, `kind`, `name`, `actor`, `deleted_at` | `destructiveHint`. A Track or role family is refused while its name or ID is taken, and a role family while its Track is missing. For `cv`, `current` is the revision `read_cv` gives; for `cv_file`, the version `read_general_cv_file` gives; `""` when there is none. What is replaced is kept as a new item. A `source` needs `confirmed: true` (Workspace settings, above) |

### Application details

A client corrects an Application's details and notes only when the Owner asks for that change in
this session (ADR-0022). Every write needs the revision the client read and refuses a stale one,
and keeps what it replaces first (SCHEMA.md, Application details over MCP). The activity log
names the tool and the Application, never a value.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `edit_application` | `id`, `expected_revision`, `fields` | `id`, `updated`, `version?`, `revision` | `destructiveHint`. Every `meta.yml` key but `status_log`, `schema`, `added_by` and `filter_overruled`; `next_step` is `{at, what}`, `contacts` the whole list (at most 50), `null` clears. `fit` needs ad text, `close_reason` a Rejected or Withdrawn Application, and `filter_reason` is only corrected or cleared |
| `set_interest` | `id`, `expected_revision`, `interest` | as `edit_application` | `destructiveHint`. `High`, `Medium`, `Low`, or `""` to use the prediction again |
| `edit_notes` | `id`, `text`, `expected_revision` | `id`, `revision`, `changed`, `version?` | `destructiveHint`. Replaces `notes.md`, at most 1 MiB; `""` empties it. `expected_revision` is from `read_application_file`, or `""` when there is no `notes.md`, which it then makes |
| `application_history` | `id`, `version?` | `versions` (`version`, `file`, `changed?`, `values?`, `actor`, `tool`, `recorded`, `damaged?`), `text?` | read-only. Newest first. A `damaged` version cannot be read or restored; the others still can. `values` are what a change to the record replaced; `version` adds the text of a `notes` version |
| `restore_application_version` | `id`, `version`, `expected_revision` | `id`, `file`, `version?` | `destructiveHint`. Puts that version's values, or the bytes of `notes.md`, back, keeping what it replaces. `expected_revision` is the Application's for `record`, the notes' for `notes`. Refused for a renamed or removed Track, or a value its guard no longer allows |

`update_application` keeps what it replaces too, so `application_history` lists it. The Status
history is not part of any version, so no restore changes it.

### Feedback

| Tool | Input | Output | Notes |
|---|---|---|---|
| `record_feedback` | `note`, 1 to 1,000 characters | `path` | appends one line, with the date and app version, to `.rolecall-feedback.md` in the Workspace, creating it (`0600`) on the first note. Cuts an address to its host. `refused` when the file reaches 256 KiB. No tool or resource reads it (ADR-0020) |

### Status

| Tool | Input | Notes |
|---|---|---|
| `move_application` | `id`, `status`, `application_id?`, `force?` | `destructiveHint`. Freezes `sent/` on Applied, moving one with other documents to `sent.earlier-<date>/` with a `warning`, and requires Ready documents, including current PDFs (SCHEMA.md), unless `force` is set. Dismisses only a Lead or Draft that was never sent (below) |

**Dismissing.** `move_application` and `apply_rules` refuse an Application whose `status_log` holds
`Applied` or any later Status, whatever its Status is now, so moving it back to Lead first changes
nothing. That includes a move to Applied made by mistake and undone, as the log keeps both entries.
The Owner can still dismiss it in Rolecall.

## Resources

| URI | Content |
|---|---|
| `rolecall://profile` | the Profile files, read-only |
| `rolecall://profile/form-answers` | `form-answers.yml`, checked (below) |
| `rolecall://writing-rules` | the Plugin's writing rules |
| `rolecall://settings` | Tracks, Search area, and Search rules: `max_posting_age_days`, `expiry_warning_days`, `ambiguous_age_labels`, `max_applicants`, `max_contract_months`, and `exclude_titles`. Also returns configured `visa` fields and `paused_tracks` when present. Use `list_sources` for the Source registry and per-Source rules |
| `rolecall://search/roles` | Optional role catalogue as JSON. Includes roles on active Tracks |
| `rolecall://search/sweep-report` | Latest Sweep report up to 1 MiB, including candidate URLs and coverage. Use `read_sweep_report` for larger reports |

### Track management

These tools are available in a migrated Workspace. They leave Documents and Status history
attached to the same Application when a Track is renamed or when `update_application`
changes its `track` field.

| Tool | Input | Result |
| --- | --- | --- |
| `list_tracks` | — | Ordered Tracks, pause state and editable roles, with a revision for each Track and role |
| `create_track` | `name` | Appends a Track. The folders `jobs/` uses for something else (`_archive`, `manual-sweeps`, names starting with `.`) are `invalid` |
| `rename_track` | `name`, `new_name` | Renames the same Track |
| `reorder_tracks` | `names` with each Track once | Sets display and discovery order |
| `set_track_paused` | `name`, `paused` | Changes discovery eligibility |
| `save_target_role` | `id`, `track`, `category`, `priority`, `titles`, `search_terms`, `evidence`, `gaps`, `revision?` | Creates a role or updates it at the supplied revision. The first title is the primary title. To move a role between Tracks, send its fields and current revision from `list_tracks`, changing only `track` |
| `get_track_positioning` | `name` | Reads emphasis, tone, restrictions and revision for one Track |
| `save_track_positioning` | `name`, `emphasis`, `tone`, `restrictions`, `revision` | Replaces the three fields at the supplied revision |
| `apply_track_suggestion` | `approved`, `create_track`, `role`, `positioning` | Saves a new role and its positioning together, optionally creating the Track |

For an approved suggestion, use the `save_target_role` fields in `role` with no
revision. Supply all three text fields and the current revision in `positioning`.
Use revision zero for unset positioning. Review the proposal again if a revision
changes. Existing role edits go through `save_target_role`.

**`rolecall://profile/form-answers`** is JSON, `application/json`, and checked against the
`form-answers.yml` section of SCHEMA.md:

```json
{"answers": {"schema": 1, "unknown_policy": "ask", "identity": {"legal_first": "Alex"},
             "work_rights": {"needs_sponsorship": true}},
 "warnings": [{"line": 7, "message": "unknown key nickname ignored"}]}
```

- `answers` holds each answer that is not blank, a section's under its name; `schema` and
  `unknown_policy` are always there. `needs_sponsorship` is a boolean; the rest is text.
  An answer that is not there is unknown: ask the Owner. An `always_ask` or out of date answer
  is not there; `read_form_answers` says why.
- `warnings` is `[]` for a clean file. Each entry names the `line` and the unknown section or
  key (`identity.legal_frist`) that was left out of `answers`. It never carries a value.
- A file that breaks the format, or whose `schema`, `unknown_policy`, `consents` or
  `needs_sponsorship` is outside its list, is a `malformed` error naming the path, line and
  key (`profile/form-answers.yml: line 2: consents.privacy_statement must be accept or
  decline`). It never quotes the file (ADR-0005). A missing file is `not_found`.

The skill drafts Profile changes for review. The Owner saves them in the Desktop app or their
Editor, or asks the client to save them with the Profile tools. The search resources refuse linked files and responses over 1 MiB.

## Migration

The tools replaced the Plugin's Python scripts in stages, each shipped on its own. Skills switched
from a script to a tool in the same change that added the tool.

| Stage | Tools | Replaced |
|---|---|---|
| 1 | read tools, `capture_lead`, `update_application`, `update_jd`, `set_fit`, `write_document`, `move_application` | `new-job.py`, `set-fit.py`, `check-jobs.py` (deleted) |
| 2 | `check_rules`, `apply_rules`, `find_duplicates`, `profile_drift`, resources, `follow_up` on the read tools | `rules.py`, `drift.py`, `form-answers.py` (deleted) |
| 3 | `build_documents`, `build_cv` | `build.py` (deleted) |
| 4 | `list_sources`, `run_sweep` | `sweep.py`, `boards.py`, `aggregator.py`, `httpfetch.py`, `signals.py`, `sweepreport.py` (deleted) |
| 5 | `import_applications` | `import_csv.py` (deleted) |

The last scripts (`meta.py`, `adfacts.py`, `import_csv.py`, `migrate.py`, `sync-github.py` and their
shared modules) worked only on a folder from before v1 and are deleted. v0.9.0 is the last release that
has them. No tool replaces `sync-github.py`, so nothing refreshes the GitHub fact table in
`profile/projects.md`.

## Open questions

- Should skills also be served as MCP prompts, so clients without Agent Skills get them?

### Browser submission

`browser_submission` is a destructive local tool on SQLite Workspaces. The Harness
owns the browser and attests to approval and employer confirmation. Rolecall never
clicks Submit. See the [Harness procedure](../../plugin/skills/rolecall/references/submit.md).

Pass the Application `id` and `action`. Use `status` to recover an attempt.
When `prepare` returns `set_aside`, a `sent/` that no submission made is now in that folder: tell the Owner.
`prepare` returns private local PDF paths for browser upload only and an `attempt`.
Every subsequent change requires that attempt. `cancel` discards a prepared review.
`approve` requires `approved: true` and `form_revision`, the revision of the
[form record](#form-records) the Owner reviewed. It is refused unless that is the current
revision and the record is `ready_for_approval`. It durably marks the attempt `verify` before
returning `submit_once`. If the disk does not confirm the mark, the call fails: do not submit the form. While unresolved, `get_application.submission_state` shows
`verify` and conflicting Status moves are refused. Only `confirm` or `not_received`
with `confirmed: true` resolve it. Confirmation saves just the staged PDFs the form record lists and the optional
receipt, with the form record as text, in the sent packet and records Applied. If that is
interrupted, repeat `confirm`. Once the sent packet is saved, its receipt and time stand: a
repeat may leave `receipt` out, but one with a different receipt is refused.

If the sent packet of an interrupted submission, its manifest included, was changed or had a file added, the next
`confirm`, `owner_submitted` or `cancel` keeps it whole in `sent.unfinished-<date>/`. The first two
then make the packet again from the staged PDFs, with its first receipt and time. Only files its manifest lists are recorded as
sent. If the staged PDFs are gone too, the call is refused and nothing changes. Rolecall tells the Owner
of the folder, and `check_workspace` names it. Only `prepare` returns `set_aside`.

`owner_submitted` records that the Owner submitted a `prepared` attempt themselves. It
closes the attempt and moves the Application to Applied in one call.

| Field | Rule |
| --- | --- |
| `confirmed` | Required `true`: the Owner said they submitted it. No success page is needed |
| `sent` | Required: each prepared file the employer received, `resume`, `cover-letter` or both. Only those staged PDFs are saved in the sent packet. Refused with any other action |
| `receipt` | Optional, as for `confirm` |

An attempt in `verify` is refused and still needs `confirm` or `not_received`.

Before anything else, a valid call blocks `approve` for that attempt twice: with a mark in
the staged folder and in SQLite. Either one is enough, and it lasts until the record is
finished or cancelled. If saving then fails or is interrupted, the attempt stays prepared:
repeat `owner_submitted`. `approve` can still be granted if neither was saved: Rolecall
refused or never received the call, could not get the Workspace lock or read the attempt,
was stopped before its first write, or both writes failed. Every `owner_submitted` error
therefore tells the client not to approve or submit again.

Repeating a call that
succeeded returns `applied` only for the same attempt, files and receipt. Anything else is
refused and changes nothing.

Manual submissions retain their
existing Desktop route when no attempt is outstanding.

### Form records

What a client entered in an employer's form, for the Owner to review before saying yes and to
look back on ([ADR 0027](../adr/0027-keep-a-record-of-each-browser-form.md)). Each Application
has at most one. A client may fill several forms, but each approval and submission is of one
Application.

| Tool | Input | Output | Notes |
|---|---|---|---|
| `save_form_record` | `id`, `revision`, `url`, `questions`, `consents`, `files`, `blocked?` | the record, as `read_form_record` | everyday work. Replaces the whole record at the revision read, `0` for a new one |
| `read_form_record` | `id` | `id`, `revision`, `state`, `reason?`, `filled_at`, `url`, `blocked?`, `questions`, `consents`, `files` | read-only. `not_found` when there is none |
| `list_form_records` | `state?` | `forms`: `id`, `title`, `company`, `state`, `reason?`, `url`, `filled_at`, `revision`, `needs_answers` | read-only. Without `state`, every form not submitted. `needs_answers` lists the questions that wait. It returns no answers |

| Input | Shape |
|---|---|
| `questions` | `question`, `sensitive?`, `key?` and one of `answer`, `blank` (why) and `not_kept`. `needs_answer` goes with `blank` |
| `consents` | `text`, `sensitive?`, `key?` and one of `ticked` and `not_kept`. `needs_answer` goes with `ticked: false` |
| `files` | `resume` and/or `cover-letter`: prepared files attached to the form. Rolecall records their names and digests |

- **State** is worked out on each read. `blocked` says why in `reason`: what the client reported,
  no prepared or current PDFs, or an approved attempt that is not settled. `needs_answers` has a
  question or consent with `needs_answer`. `ready_for_approval` means `approve` would go ahead.
  `submitted` is final. `owner_submitted` corrects `files` to those the Owner says were received.
- **A change is a new revision**, so an approval of the earlier one is refused. Saving the same
  record again only updates `filled_at`. Once approved, the record cannot change: use
  `not_received` if Submit was certainly never clicked, then prepare, save and approve again.
- **Sensitive answers** follow [SCHEMA.md](SCHEMA.md#form-records). `sensitive` left out counts as
  `true`, and a sensitive answer is kept only when it is the one the Owner saved. `not_kept` says that the
  item was answered and the answer is not saved. An `answer` that is not kept always makes a
  new revision, because Rolecall cannot tell whether it changed.
- At most 300 questions and consents and 256 KiB.

### Browser submission smoke test

For an interactive smoke test, run these commands from the repository root.

```sh
cd internal/mcp/tests
sandbox=$(mktemp -d)
go test -c -o "$sandbox/simulator"
ROLECALL_SIMULATOR=1 "$sandbox/simulator" -test.run '^TestSimulatedEmployer$' -test.v
```

Use the Harness browser with only the printed loopback URL and synthetic PDFs for
each case. Simulate login and pause on the empty notice period. Use the test answer
`2 weeks`, upload both files, then review. Enter `refuse` at the first terminal prompt
and close the form without submitting. In each remaining case enter `approve`, wait
for permission, click once and report the displayed timeout or receipt to the terminal.
