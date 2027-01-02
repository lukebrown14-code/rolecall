# Tracking Applications and reminders

Rolecall organises every saved role from first discovery to final outcome across dedicated queues, a cross-Track table, and optional local reminders.

## Desktop screens

| Screen | What it shows |
| --- | --- |
| **Today** | What is booked or closes today, tomorrow and this week, what you missed, and the follow-ups, offers and Leads waiting on you |
| **Leads** | Leads to decide on. Choose one to read a summary in its row, then **Shortlist** or **Dismiss** it. Tabs hold **Dismissed** and rule-removed **Filtered** ones |
| **Preparing** | `Shortlisted` and `Draft` Applications, what each still needs and when it closes |
| **Waiting to hear** | `Applied` Applications, how long each has been quiet and which follow-ups are due |
| **Interviews & offers** | `Interviewing`, `Offer` and `Accepted`, with what is booked next |
| **All applications** | Every Application across Tracks in one table, with a **Closed** tab (`Rejected`, `Withdrawn`) |
| **Search** | Search every Application, open and closed: names, people, notes, interviews, gaps, places and ads. Also finds pages of Profile and Settings |
| **Profile** | Your Contact table, structured Experience/Projects/Education entries, writing rules, and CVs |
| **How it's going** | What your applications led to, in sentences: each week, by Track, how far they got, why they ended, and the gaps ads name most |
| **Settings** | Search preferences, job boards, listing limits, Tracks, document limits, and AI guardrails; plus appearance, reminders, folders, and backup/export |
| **Help** | Glossary terms and status glyphs used across the app |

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

- **Add, edit, and move:** Choose **Add a Lead** (Title and Company required), or paste a job URL and select **Fetch the ad**. Each Application has a page with its dates, notes, Fit, ad, files and People. Its Status opens **Change Status**, which bulk selection also offers, and **Undo** reverses your last change.
- **Long lists:** Each list shows 20 rows a page. Choose a column heading to sort. **Filters**, on All applications, narrows by Fit, Interest, pay and more. Ticks carry from page to page, so you can close or follow up on several at once.
- **After you accept a job:** Rolecall stops asking about the rest. **Close the search** withdraws the other sent Applications and dismisses the unsent ones. One **Undo** puts them back.
- **Sent earlier?** **Record as applied** has an optional **Sent on** day. Follow-ups and How it's going count from it.
- **Interviews:** An interview's page has a **Briefing**: when, where, who, your notes, questions to rehearse and what you sent. Afterwards, choose **How did it go?**.
- **Mistakes:** In **Change Status**, choose **Put it back** when a Status was recorded by mistake. The history keeps both, and counts leave the mistake out.
- **Live refresh:** Open views refresh automatically over Server-Sent Events whenever `rolecall mcp` or your Editor updates Workspace files.

## Use Rolecall without an AI client

An AI client is optional. To track applications manually:

1. Configure a GUI Editor (such as `code --wait`) under **Settings › Folders and editor**.
2. Add a Lead, assign a Track (for example, `SWE` or `Marketing`), and paste the job ad into `jd.md`.
3. Attach your own Resume and Cover letter PDFs on the record so the Application marks **Ready**, then move it to **Applied** to freeze a copy in `sent/`.
4. Record follow-ups when a sent Application goes `follow_up_days` (default 14) without a response, and log optional close reasons when moving to `Rejected` or `Withdrawn`.

## Reminders

Under **Settings › Reminders**, choose lead times (`Off`, `At the time`, `15 minutes before`, `1 hour before`, or `1 day before`) for **Deadlines**, **Follow-ups**, **Interviews**, and **Assessments**. All four default to `Off`, and date-only entries alert at 9:00 am local time.

While running, Rolecall checks every 30 seconds and triggers system notifications via `notify-send` on Linux and `osascript` on macOS. Quitting stops checks—no background daemon runs. Missed alerts from the past 24 hours appear under **Reminders** in the app header, and Rolecall records attempts under `reminders/` beside `config.toml` so changing lead times does not repeat delivered alerts. An alert that falls due while Rolecall asks about an Editor shows after you answer.
