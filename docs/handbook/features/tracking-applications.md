# Tracking Applications and reminders

Rolecall organises every saved role from first discovery to final outcome across dedicated queues, a cross-Track table, and optional local reminders.

## Desktop screens

| Screen | What it shows |
| --- | --- |
| **Today** | Urgent items: closing dates, booked interviews or next steps, and overdue follow-ups |
| **Leads** | Unsent Leads, plus **Dismissed** and rule-removed **Filtered** views |
| **Drafts** | Applications in preparation, plus a **Deadlines** view ordered by closing date |
| **Submitted** | Sent Applications by Status (`Applied`, `Interviewing`, `Offer`, `Accepted`), with `Closed` (`Rejected`, `Withdrawn`) folded |
| **Pipeline** | Cross-Track table or board across every stage from `Lead` and `Shortlisted` to `Closed`, with **Include inactive** |
| **Search all** | Search across every Application by company, title, or Person |
| **Profile** | Your Contact table, structured Experience/Projects/Education entries, writing rules, and CVs |
| **More › Stats** | Historical funnel vs current counts, response rate, 12-week volume, per-Track breakdown, close reasons, and Profile gaps |
| **More › Settings** | Search preferences, job boards, listing limits, Tracks, document limits, and AI guardrails; plus appearance, reminders, folders, and backup/export |
| **More › Help** | Glossary terms and status glyphs used across the app |

```mermaid
flowchart TD
    Lead["Lead / Shortlisted"] -->|start or build PDFs| Draft["Draft"]
    Lead -->|skip| Dismissed["Dismissed / Filtered"]
    Draft -->|skip| Dismissed
    Draft -->|freeze sent/ packet| Applied["Applied"]
    Applied --> Interviewing["Interviewing"]
    Interviewing --> Offer["Offer"]
    Offer --> Accepted["Accepted"]
    Applied --> Closed["Closed: Rejected or Withdrawn"]
    Interviewing --> Closed
    Offer --> Closed
```

- **Add, edit, and move:** Choose **Add a Lead** (Title and Company required), or paste a job URL and select **Fetch the ad**. Use **Edit** to record next steps and People, **Move** (or bulk selection) to change Status, and **More › Undo** to reverse your last change.
- **Live refresh:** Open views refresh automatically over Server-Sent Events whenever `rolecall mcp` or your Editor updates Workspace files.

## Use Rolecall without an AI client

An AI client is optional. To track applications manually:

1. Configure a GUI Editor (such as `code --wait`) under **More › Settings › Folders and editor**.
2. Add a Lead, assign a Track (for example, `SWE` or `Marketing`), and paste the job ad into `jd.md`.
3. Attach your own Resume and Cover letter PDFs on the record so the Application marks **Ready**, then move it to **Applied** to freeze a copy in `sent/`.
4. Record follow-ups when a sent Application goes `follow_up_days` (default 14) without a response, and log optional close reasons when moving to `Rejected` or `Withdrawn`.

## Reminders

Under **More › Settings › Reminders**, choose lead times (`Off`, `At the time`, `15 minutes before`, `1 hour before`, or `1 day before`) for **Deadlines**, **Follow-ups**, **Interviews**, and **Assessments**. All four default to `Off`, and date-only entries alert at 9:00 am local time.

While running, Rolecall checks every 30 seconds and triggers system notifications via `notify-send` on Linux and `osascript` on macOS. Quitting stops checks—no background daemon runs. Missed alerts from the past 24 hours appear under **Reminders** in the app header, and Rolecall records attempts under `reminders/` beside `config.toml` so changing lead times does not repeat delivered alerts. An alert that falls due while Rolecall asks about an Editor shows after you answer.
