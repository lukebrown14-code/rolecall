# Functional coverage

Checked against **the app's own code**, screen by screen, on 2 January 2027. The earlier check used an inventory of the app, which was incomplete, so this page wrongly said nothing was missing. About 30 things were. They are listed under [Added after comparing with the app](#added-after-comparing-with-the-app).

One person made this comparison, by reading the code. It may still have missed something. The rows marked Removed, Combined and Simpler are choices for you to accept or refuse.

**Works** = you can do it here. **Simulated** = shown, but nothing outside the page happens.

## Screens

| Original | Here | State |
| --- | --- | --- |
| Today | Today | Works |
| Leads, with Shortlisted, Dismissed, Filtered | Leads (three tabs); Shortlisted is in Preparing | Works |
| Drafts | Preparing | Works |
| Submitted, with Closed | Waiting to hear; Interviews & offers; Closed | Works |
| Pipeline table, choosable columns | All applications, Columns | Works |
| Pipeline board | Group by Status, in the same table | Works, changed |
| Search all | Search | Works |
| Profile, all sections | Profile | Works |
| Settings, all pages | Settings | Works |
| Stats | How it's going | Works |
| Help | Help | Works |
| Recovery | Couldn't open your Workspace | Simulated |
| Record, seven tabs | One page, plus Briefing | Works |
| First run | First page of the daybook | Works |

## Capabilities

| Area | Capability | State |
| --- | --- | --- |
| Applications | Add by hand, edit every field, duplicate warning | Works |
| | Add from a link | Simulated |
| | Dismiss, restore, change Status of one or several, undo | Works |
| | Put right a Status recorded by mistake | Works; needs one new field |
| | Withdraw from what is still open after accepting | Works |
| | All ten Statuses and append-only history | Works |
| Timing | Dates in plain words, next step, interviews and assessments | Works |
| | Follow-up reminders after a set number of days | Works; desktop alerts simulated |
| | Same-day clashes | Works, shown when you move something |
| Judgement | Fit with evidence and gaps; Interest set by you | Works |
| Documents | Resume and cover letter states, read, attach, remove | Works; only the file's name is kept |
| | Written by an AI client, built to PDF | Simulated: a prompt to copy |
| | Download | Simulated |
| | Earlier versions, put one back | Works |
| | Read-only copy of what was sent | Works |
| People and notes | Several people, Markdown notes | Works |
| Interviews | Place, people, outcome, practice questions, questions to ask | Works |
| Profile | Edit every section, move lines, reusable answers, evidence, private notes, links to check, history | Works. Projects, Education and private notes were missing until 1 January 2027 |
| | Import a resume, general CV file | Simulated |
| Search set-up | Places, remote rules, pay, sponsorship, boards, limits, Tracks | Works; the demo's Leads are not filtered again |
| | Check a job board | Simulated |
| AI client | Six guardrails: Block, Ask, Allow | Works |
| | Connect, send a task | Simulated |
| Data | Backup, restore, export, folders | Simulated |
| Appearance | Light, dark, system; 100% and 120% text | Works |

## States

| State | How to see it |
| --- | --- |
| Empty, no matches | Add `?scenario=new`; or type nonsense in a filter |
| Loading, missing folder, save fails, save waits, read-only | Help → Problems, to try |
| Edit clash, missing Downloads folder, unreadable records, news after an update, AI task progress | Help → Problems, to try |
| Field errors | Add a Lead with nothing in it |
| Confirmation, destructive | Settings → What it may change → Allow; or remove a Track |
| Missing and very long data | `?scenario=messy` |
| 410 applications | `?scenario=heavy` |
| No AI client | `?client=none` |
| An interview that has passed | `?now=15:00` |

"Permission restrictions" means a read-only Workspace here. Rolecall has one user and no roles.

## Added after comparing with the app

`node tools/gaps.cjs` tries each of these.

| Where | What was missing |
| --- | --- |
| Record | What carries over, what is unclear, an earlier Fit, and an Interest your AI client suggests |
| | Visa sponsorship, extension, where else the ad is listed, and the pay you asked for |
| | Editing the source, recruiter, contract, currency, pay per week or month, and the ad's text |
| | A warning when a record changed while you were editing it |
| | Choosing the main contact |
| Documents | Working files after sending, Word copies, opening in your editor, and what changed between versions |
| | A question when a download is already there, and a message when the Downloads folder is missing |
| Dates | Dates that are neither an interview nor an assessment, work due, notes, and what a date said before |
| Interview | Writing, changing and removing questions to rehearse |
| Status | Any Status, and a close reason in your own words. Several applications recorded as sent at once |
| AI client | Choosing the task, and following its progress at the foot of the side bar |
| Leads | The age-limit warning. Settings had it; the list never showed it |
| All applications | Filters for Fit, Interest, pay, arrangement, closing date and source. Records that can't be read |
| Settings | Updates, Downloads folder, opening another Workspace, and a folder for a restore |
| | What guardrails always protect, and what they cannot stop |
| | A board's platform, companies and applicant limit. Real controls where a Track differs |
| Everywhere | News shown once after an update. New Zealand pay marked NZ$; it read as Australian dollars |

## What changed

### Removed

| What | Why |
| --- | --- |
| The calendar bar (from B) | You asked |
| Keycaps, single-letter keys, command palette (from B) | Accepted decisions ruled them out |
| Filled, outlined and dashed squares (from B) | They needed a legend. The word was already there |
| Timelines inside list rows (from B) | Too small to read; repeated the columns |
| The board | At real sizes it was mostly empty columns. Group by Status keeps the answer |
| Employer monograms, document meters | Decoration, and a code to learn |
| List density setting | One row height that works. **Say if you use the compact one** |
| Focus mode | Records are already full width |

### Simpler here than in the app

| What the app does | Here |
| --- | --- |
| Asks what to do with a booked interview when you change Status | It stays. If the job closes, the record says "Not happening" |
| Asks file by file when several downloads are already there | One question for both files |
| Has you type an ID for each target role | Rolecall makes it |

### Combined

| What | Into |
| --- | --- |
| The reminders menu in the top bar | Today |
| "Boards to search" and each board's own switch | One switch for each board |
| Seven record tabs | One page |
| Drafts and Shortlisted | Preparing |
| Description, Fit and Gaps, beside your notes | The Leads summary and the record |
| Follow-ups from several lists | One group on Today, and Waiting to hear |

### Changed

| What | How |
| --- | --- |
| Top bar | Side spine |
| Submitted | Split by who acts next |
| Fit in the interface | Strong, Good, Marginal, Poor, in words. See [open decisions](07-open-decisions.md) |
| Search | Also reads notes, interviews and ads |

### Introduced

| What | Needs new storage? |
| --- | --- |
| Compare, with pay on one scale | No |
| **Offered pay**, and the line it draws | **Yes, one field** |
| Briefing page, and its print | No |
| Record how it went | No: an interview's outcome |
| Remind me later | No: uses next step |
| No reply. Close it | No: Rejected, with a reason |
| Which Friday? | No |
| New since yesterday | Confirm the added date |
| Silence bar | No |
