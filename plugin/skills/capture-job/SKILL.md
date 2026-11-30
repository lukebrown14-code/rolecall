---
name: capture-job
description: Capture a job advertisement into a new Rolecall Application. Use when the Owner gives a job ad URL or pastes ad text and asks to capture, save, add, or start an application for it.
---

# Capture job

> **Plugin paths.** `${CLAUDE_PLUGIN_ROOT}` is this plugin's folder (the one holding `skills/`
> and `scripts/`). Claude Code fills it in; in another harness, or if it reaches the shell
> unexpanded, use the absolute path of the folder two levels above this file. Never run a
> script by a path relative to the Workspace, and never hand-write `meta.yml` because a
> script was not found: stop and say which path failed.

Turn a job advertisement into an Application folder. Capture is mechanical and is not a
decision — the Fit assessment is, and it comes next.

**Do not capture and then jump to documents.** Capture is the first of three steps:
capture → assess Fit → prepare documents. The file contract is `SCHEMA.md` at the repository
root; this skill only records what the schema allows.

## 1. Check the URL first

Every writer resolves the Workspace from `--data <path>` or `ROLECALL_WORKSPACE`. Before
capturing a URL, ask whether it is already in the Workspace:

```sh
python3 "${CLAUDE_PLUGIN_ROOT}/scripts/meta.py" --data "$ROLECALL_WORKSPACE" find-url https://example.test/jobs/123
```

An empty list means the URL is new. (A listing already captured is refused later by the
script, which also checks each saved `aggregator_url`.) A non-empty list names the Application folders that already
belong to it, whatever their Status. **Do not create a duplicate.** Report the existing folder
and stop, unless the Owner explicitly wants a second Application (a re-advertised role, for
example) — then say so in the report.

## 2. Pick the source

`new-job.py` takes exactly one source of ad text:

```sh
python3 "${CLAUDE_PLUGIN_ROOT}/scripts/new-job.py" --track SWE --url https://example.test/jobs/123   # fetch a URL
python3 "${CLAUDE_PLUGIN_ROOT}/scripts/new-job.py" --track SWE --file ~/Desktop/jd.txt              # read a file
python3 "${CLAUDE_PLUGIN_ROOT}/scripts/new-job.py" --track SWE --paste                              # read stdin
```

**Fetch the raw page, always.** For a URL, use `new-job.py --url` (it fetches the page itself
with `httpfetch`: http and https only, size-capped). Never read the ad with the agent's web-fetch
tool: that returns a summary, and the saved `jd.md` loses detail (a Jora copy held about half of
the employer's own ad). Pass the URL straight to the script, and do not paste fetched text into
`--paste`.

**Aggregator listings** (Jora, Adzuna, Jooble, Careerjet and the like) often hold a cut-down copy.
The script follows them for you: it reads the raw listing, finds the link on the page to the
employer's own posting, fetches that instead, and records both. `url` in `meta.yml` is the
employer's ad and `aggregator_url` is the listing it was found on. If the link cannot be read,
it captures the listing and marks `jd_completeness: summary`; say so in the report, because the
ad may be partial. `--no-follow` keeps the listing.

For a listing site the script does not know, it saves the listing's own copy. If the Owner gives you
the employer's link, or you saw it in the page the script fetched, capture that with
`--url <original> --listing-url <listing>`. Never type a link you have not seen. Seek, LinkedIn, Indeed and
Glassdoor need a login: the script says so, and the ad is captured from pasted text.

When a fetch fails, the script says why in one of these words, and what to do:

| Reason | Do |
| --- | --- |
| `login_wall`, `blocked`, `thin_page`, `non_html`, `too_short` | ask the Owner to paste the ad text, then `--paste --source <url>` |
| `not_found` | tell the Owner the ad is probably gone; ask for another link |
| `timeout`, `unreachable` | try once more, then ask for a paste |
| `bad_url` | ask the Owner for the web address again |

- `--track` is required and names one of the Workspace's tracks.
- `--paste` reads the JD from stdin, so pipe or paste the ad text in.

## 3. Override what the ad text gets wrong

The script parses Company and Title from the ad. When that is wrong or missing, override both
and record the ad URL:

```sh
python3 "${CLAUDE_PLUGIN_ROOT}/scripts/new-job.py" --track SWE --paste --source https://example.test/jobs/123 \
  --company "Acme" --role "Senior Developer"
```

- `--company` and `--role` override what the text parses to and change the folder name.
- `--source <url>` records the ad URL when the text comes from `--paste` or `--file`.
- `--posted YYYY-MM-DD` and `--posted-label "14d ago"` record when the ad was posted, when it
  says; `--applicants` and `--from linkedin` record the applicant count and the registry
  Source it came from. A Search rule the ad breaks is reported, not enforced: the Owner chose
  this ad.
- `--company` is the real employer. For an agency ad, pass the client as `--company` and the
  agency as `--recruiter`. `--search-query` records the search that found the ad, and
  `--completeness` says how much of the ad you have (`full`, `summary`, `blurb`; a short text is
  marked `blurb` by itself).
- The script stores the pay, contract terms and sponsorship it reads from the ad, flags a
  closing date it cannot read as `closes_unclear`, and **refuses a likely duplicate**, naming
  the saved folder. Tell the Owner which one; pass `--allow-duplicate` only if they say it is
  a different role.

Record the ad's own page as its URL. A search or listing page is saved with a warning: ask the
Owner for the ad's link and set it with `meta.py patch --folder <folder> --set url=<ad url>`.
Give `--posted` whenever the page shows when the ad was posted (a fetched page's own date is
read by itself), so the age rule applies.

Never type a URL you have not seen. If the ad cannot be fetched, capture it from pasted text.

## 4. What it writes

`new-job.py` creates `jobs/<track>/<slug>/` through the shared `meta.create` and prints that
folder. Use the printed path for every later write: when the name is taken the folder ends `-2`,
so a name you work out yourself can belong to another Application. It writes exactly two files:

- `meta.yml` — `schema: 1`, `title`, `company`, `track`, and `url` and `closes` only when they
  are known (an ad that never states a close date leaves the key out). The `status_log`
  holds one `Lead` entry at the capture time.
- `jd.md` — the job description as plain Markdown, **no front matter**.

It writes no `jobs/TRACKER.md` row, no `fit.md`, `resume.md`, `cover-letter.md` or `gaps.md`,
and no `out/`.

Do not edit the captured `jd.md` by hand. If the ad looked wrong, capture it again and dismiss
the mistaken folder rather than patching the text.

## 5. Writer rules

- Never append any other Status from this skill. The only entry capture writes is the new
  folder's first `Lead`. Append another Status only when the Owner explicitly asks in that
  session, and only through the TUI or the shared writer, never by editing the log by hand.
- Never touch `notes.md`, `sent/` or the Profile fact table (`profile/projects.md`).
- Never rewrite `meta.yml`; set keys through the shared writer so unknown keys and comments
  survive byte for byte.
- Capture never decides Fit. Leave that to the assessment step.

## 6. Hand back

Report the folder path, the keys recorded (including whether `closes` was supplied), and any
visa or clearance signals the script printed — those are the usual reason a role is a
don't-apply. Then assess Fit before any tailoring happens.
