# Product decisions: Rolecall

- **Purpose:** track job applications, deadlines and follow-ups in a private Desktop app. Data stays on the Owner's computer.
- **Audience:** people running their own job search, with or without an AI client.
- **Core job:** find suitable roles, apply, and know what to do next.
- **Feature-complete criteria:** open.

## 2026-12-30 — Job board searches by an AI client are unconfirmed until the Owner checks them

- **Decision** — Every browser and hand-searched Source starts as **Unconfirmed**. The Owner compares the AI client's last search with the site, then confirms it. Only the Owner can confirm. A confirmation expires after 30 days, or when the Source's address or search link changes. Automatic boards show **Checked by Rolecall**. The reason: the Owner does not want to have to trust the AI client's own report.
- **Evidence** — Owner's stated concern, 2026-12-30. No missed job has been observed. Separately, code tests the same day showed that Greenhouse, Ashby, SmartRecruiters and Michael Page report 0 jobs, with no error, for a reply in the wrong shape. That must be fixed before **Checked by Rolecall** is true. The assumption that the Owner will really compare the two lists is untested. The 30 days is a guess.
- **Alternatives** — A confirmation that never expires: one good search does not prove later ones. Rolecall searching Seek or LinkedIn itself: they refuse direct requests, and working around that is fragile and may break their terms. Comparing against the boards' own job alerts: suggested, not taken up.
- **Revisit** — After the first few checks. If one takes more than a few minutes, simplify it. If repeat checks never find a problem, lengthen the expiry; if they often do, shorten it.

## 2026-12-30 — Rolecall keeps a readable record of skipped jobs; file formats stay as they are

- **Release (2026-12-31)** — This ships in v0.12, an AI client release from `main` before V1, with the job board search checks above (#631). V1 stays focused on the Desktop app and includes both.
- **Decision** — Rolecall saves a short record of every job ad the AI client skips or excludes: title, company, link, Track, reason, date and the search settings used. It does not save the ad text or create an Application. The Owner can review the list and save a skipped job as a Lead. A change to the search settings makes the job eligible for assessment again. The split between SQLite, Markdown and PDF files does not change. The reason: the Owner cannot check the AI client's judgement when skipped jobs are forgotten. Tracked in #637.
- **Evidence** — Code and guide review of `v1`, 2026-12-30. Skips are forgotten by default; when remembered, only a digest and a reason are kept, and an old skip outlives the settings that caused it. No wrongly skipped job has been observed. The assumption that the Owner will review the list is untested.
- **Alternatives** — Adding the records just after V1: suggested to avoid a late database upgrade, but the Owner chose V1. A full job folder for each skipped ad: more than a review needs. Restructuring the file formats: adds upgrade risk and fixes no known problem.
- **Revisit** — After the first few searches with the list. If the Owner never opens it or agrees with every skip, simplify it. If good jobs are often skipped, review the search settings and the assessment rules.
