# How the Rolecall app works

Reference for Rolecall help. For the words the app uses, its **Help**
page is authoritative; for the Owner's own paths, `rolecall doctor` is.

## Setup

Run `rolecall` to open the Desktop app and choose a Workspace. Use `rolecall --dir PATH`
to select a specific Workspace. `rolecall doctor` checks your local setup and
`rolecall export` exports your records.

The Harness starts `rolecall mcp` over stdio and works with your selected Workspace through
its tools. Both interfaces can run together. Follow the
[Harness setup guide](https://github.com/lukebrown14-code/rolecall/blob/main/docs/harnesses.md)
to connect them. Set up your Contact in Profile. You can ask Rolecall to help draft the
rest of your Profile for review.

## Workspace layout

Desktop and MCP share a local Workspace. Rolecall keeps Applications, Profile evidence,
reusable answers, Tracks and settings in `rolecall.sqlite`. It manages drafts, attachments,
built PDFs and sent copies under `jobs/`, and general CVs under `cv/`. Use the app or MCP
to edit records. Legacy `workspace.json` and `meta.yml` files no longer drive the app after
migration. Never edit the database or its history files directly.

Use Settings to back up the Workspace before moving it. Restore to a separate folder.
The portable ZIP is for reading records and documents outside Rolecall and omits full history.
Both contain private data. Keep them in a private location.

## Screens

The column down the left has **Add a Lead** and Search, then Today, Leads, Preparing,
Waiting to hear, Interviews & offers and All applications, then How it’s going, Profile, Settings and Help. Undo is at its foot.

| Screen | Shows and does |
| --- | --- |
| Today | interviews, next steps and closing dates by day, ads that closed unsent, follow-ups due, offers to answer, files ready to send, Leads to decide and what was done today |
| Leads | Leads, with views for Dismissed and Filtered |
| Preparing | Shortlisted and Draft Applications, what each still needs and when it closes |
| Waiting to hear | Applied Applications, how long each has been quiet and the follow-ups due |
| Interviews & offers | Interviewing, Offer and Accepted Applications, with what is booked next |
| All applications | every Application across Tracks, whatever its Status, with a Closed tab |
| Search | every Application, found by company, title, person, note or ad text |
| How it’s going | how many sent Applications led to an interview, by Track and by Source, why roles ended, and the gaps that ads keep asking for |
| Profile | the Contact, reusable form answers, the general CV, private notes and earlier versions, then under What your AI uses each section documents are written from; all of it can be edited there |
| Settings | Tracks and Reminders; this computer’s Appearance, Folders and editor, Backup and export, and Updates; then under What your AI uses: About your AI, Connect your AI, What it may change, Job search, Job boards, Ads to skip and Document limits |
| Help | where things are and what the words mean |

A list fills the window and each Application opens as a page of its own. Filter a list by name,
person or note, change the Track, choose a column heading to sort, and tick rows to act on several
at once. Lists show 20 rows a page. **Add a Lead** reads one line such as “Backend Engineer at Curlew Bay, closes next friday” or
a link to the ad (Company and Title required; Fetch the ad fills in the rest, and it warns before
saving a likely duplicate). **Edit** changes the details, a next step
(a date and what it is) and a Person. **Change Status** moves it on; **Dismiss** sets Dismissed;
**Undo** reverses the last change. Files open in the Owner's Editor and PDFs download. The app has
no keyboard shortcuts, no command palette and no Build button. It updates when files change;
Profile has a **Refresh** button and Settings › Folders and editor a **Reload files** button
that re-read the Workspace.

## Statuses

Lead → Shortlisted → Draft → Applied → Interviewing → Offer → Accepted.
Applications can also be Rejected, Withdrawn or Dismissed. Building a Lead or Shortlisted
Application moves it to Draft. Moving to Applied records a submission. A Harness browser
submission requires explicit approval and confirmation. Check uncertain results before retrying.
Dismissed keeps the
Application, restorable, and future Sweeps skip it. A Lead a Search rule removed (too old, over a
Source's applicant cap, a blocker in the ad) is Dismissed with its reason and listed under
Leads › **Filtered**; restore it there and no rule removes it again. A Lead with a posting
date shows its age, and warns as it nears the age limit.

**Closing dates:** Preparing starts with the nearest closing date, and Today shows what closes
soon. A Lead or Draft shows its pay as an annual AUD estimate (flagged when a figure
looks mislabelled, such as $900 an hour), its contract term against the visa cap in Settings ›
Job search, whether it needs sponsorship, and "ad summary only" when `jd.md` is not the full ad. An
agency ad reads "AGL via Chandler Macleod". **How it’s going** ends with the gaps
listed across every `fit.md` and how many Applications each would unlock. **Follow-up due** is a
reminder on an Applied or Interviewing Application that has gone `follow_up_days` (default 14)
without a Status change and without the Owner recording that they followed up; it is not a
Status. Rolecall drafts `follow-up.md` and never sends. Once the Owner has
sent it, **Followed up** stores `followed_up: YYYY-MM-DD` on the Application: the reminder clears
and comes back `follow_up_days` after that day, and Undo takes it back. A Status change restarts
the count too.

**Expected salary:** the Application shows what the Owner told that employer (`salary_expected`,
`salary_basis`, `salary_stated_as` on the Application, SCHEMA.md). There is no field for it on Edit:
the Owner tells the agent what they entered and Rolecall records it, using only their
own figures. Interview prep can include it in `prep.md`.

**Documents** need a current Resume PDF and a current Cover letter PDF unless omitted.
A valid attached PDF can satisfy the same requirement as a build. A Word download does
not satisfy PDF readiness. Use Document history to review or restore a previous version.

## Settings

Change what to search for, Job boards, Tracks and document lengths in **Settings**. Each
setting is changed where it is shown. **Ads to skip** sets the age limit for postings, the
preferred contract length and how borderline labels such as "1mo ago" are decided. **Job boards**
lists every place the Sweep or the AI client searches, with its applicant limit; add, edit, turn off or check one there (a check records its access
status: works, 403, login wall or cloudflare, and makes one network request). Each board shows when
it was last searched, the jobs found and a label. **Check this source** lets the Owner compare the
last recorded search with the site and confirm it, which only they can do. A changed rule
removes nothing by itself: the search workflow runs a dry run (`check_rules`) and asks before
dismissing.

**What it may change** holds the AI guardrails, which set what the AI client may change: Profile, Form answers, Applications, Documents
and files, Tracks, and Search and settings, each at Block, Ask each time or Allow. Each starts at
Ask each time: the client prompts the Owner, and only an approval lets the change go ahead. Some
clients can answer the prompt automatically, so Ask each time is weaker than Block. A new choice
applies to the client's next change. Only the Owner changes it, there.

Machine settings live in `~/.config/rolecall/config.toml`, outside the Workspace:

- the desktop app edits `theme`, `text_size`, `follow_up_days` and `editor`
  (Appearance, Reminders, and Folders and editor), and shows `workspace` without an edit button;
- Reminders also edits `deadline_alert`, `follow_up_alert`, `interview_alert` and
  `assessment_alert`. Each can be Off, at the time, 15 minutes before, 1 hour before or
  1 day before. Desktop must be running to send the reminder.
- `automatic_update_checks` starts off. Change it in Settings or answer the first-run question.
  Rolecall writes `last_automatic_update_check` itself to record when it last tried an automatic check.
  Rolecall writes `last_opened_version` itself so it can show what changed once after an update. Do not set it by hand.
  It records which update pop-ups it has shown in `update-notices/` beside `config.toml`.
  The last update offer is cached in `update-offer.json` in the same folder.
- `compact_rows` is from an earlier version and does nothing now;
- `plugin` names the Plugin folder when the executable is not beside it;
- `downloads` is the saved destination for Download all in the Desktop app.

A terminal Editor such as `vi` cannot open from a browser; the Editor row says so. A GUI Editor
needs a wait flag, such as `code --wait`.

## When something does not show

- **A new Lead is missing.** Check the Track and view filters, then Search. Then compare the
  Workspace in `rolecall doctor` with where the skill wrote: the tools use the one `rolecall mcp`
  serves (`--dir`, else `config.toml`), so a mismatch can hide the record. A warning about `SHORTLIST.md` means the AI client has old
  instructions.
- **The skills say the tools are not connected.** The MCP server is not added to that client, or
  `rolecall` is not on its `PATH`, or the binary is v0.7.x. See `docs/harnesses.md`.
- **The app changes live** when files under `jobs/` change; `workspace.json` and `profile/` are
  re-read when their screen opens, and Refresh (Profile) or Reload files (Settings › Folders and editor) re-reads on request.
- **A row reads "Can't read …"**: its `meta.yml` is malformed; the row says the line and fix.
- **A write is refused with "changed since you opened this".** Another program, such as the AI
  client, changed the file first. Reopen the Application and try again; nothing was lost.
- **Builds fail on Contact**: the Profile is missing Name or Email (Profile warns).
- **The browser shows "Open the link rolecall printed in the terminal".** The address has no
  token, or the link is from an earlier run. Use the link the running `rolecall --browser` printed.
