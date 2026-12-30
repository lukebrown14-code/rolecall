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
