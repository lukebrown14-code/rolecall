# Sweep candidates

<how it was run>

**Not a shortlist** — nothing here has been judged
against the Profile yet. The `find-jobs` skill reads each ad and records only what is worth
applying for as a Lead Application (`jobs/<track>/<slug>/meta.yml` + `jd.md`).

Search catalogue: [Master role list](roles.json).

Swept <date> · tracks SWE, Platform · 23 fetched, 12 matched, 2 already known, 2 filtered by rules · **3 source(s) FAILED**

Scanned at <time>.

Search area: 4 role(s) kept with an unrecognised location. Check where
they are before saving them.

## Source health

**3 of 8 sources FAILED** — their jobs are missing from this sweep, not absent from the market.

Jobs found passed every rule: a Track, the Search area, the Search rules and the blockers. Saved ones count.

| Source | Target | Status | Jobs | Jobs found | Note |
| :-- | :-- | :-- | --: | --: | :-- |
| greenhouse | exampleco | ok | 8 | 3 |  |
| greenhouse | gone-board | **FAILED** | 0 | — | https://boards-api.greenhouse.io/v1/boards/gone-board/jobs?content=true -- HTTP Error 404: Not Found |
| ashby | fictional-labs | ok | 8 | 4 |  |
| ashby | broken-json | **FAILED** | 0 | — | ashby:broken-json: bad JSON |
| lever | made-up-co | ok | 2 | 1 |  |
| lever | no-such-co | **FAILED** | 0 | — | lever:no-such-co: Document not found |
| smartrecruiters | InventedPty | ok | 3 | 1 |  |
| michaelpage | https://www.michaelpage.com.au/jobs/technology | ok | 2 | 2 |  |

## Source labels

- **greenhouse** — Unconfirmed
- **ashby** — Unconfirmed
- **lever** — Unconfirmed
- **smartrecruiters** — Checked by Rolecall
- **michaelpage** — Checked by Rolecall
- **Parked boards** (disabled) — Unconfirmed

## Filtered by Search rules

Rules: posting age under 30 days; linkedin: posting age under 14 days; linkedin: at most 100 applicants (checked by hand; APIs give no count).

| Rule | Removed |
| :-- | --: |
| expired | 2 |

- Platform Engineer — Exampleco — expired: <n> days old; limit 30 days
- Developer Stale — Made Up Co — expired: <n> days old; limit 30 days

## Role coverage

Counts are title matches in unique fetched postings, not fit verdicts or a market-wide search.
Known, outside location, blocked and to assess divide the title matches into outcomes.
Partial means a source filter was used or a source failed. Not searched means the track
was excluded or no sources ran. Manual searches are not counted here.

| Role family | Role | Track | Priority | Title matches | Known | Outside location | Blocked | To assess | Coverage |
| :-- | :-- | :-- | :-- | --: | --: | --: | --: | --: | :-- |
| backend | Software Engineer | SWE | primary | 14 | 2 | 3 | 2 | 6 | Partial |
| sre | Platform Engineer | Platform | secondary | 6 | 0 | 1 | 1 | 3 | Partial |

---

## To assess (9)

### Software Engineer, Payments — Exampleco
- Sydney, NSW · closes 2099-03-01 · SWE `short contract term — suits a short-contract visa`
- https://jobs.example.test/exampleco/payments
- source: `greenhouse:exampleco`
- posted: 2099-01-02
- match: `backend` · Software Engineer · SWE · primary · title contains `software engineer`

### Developer API — Made Up Co
- Adelaide · SWE
- https://jobs.example.test/made-up-co/api
- source: `lever:made-up-co`
- posted: 2099-01-01
- match: `backend` · Software Engineer · SWE · primary · title contains `developer`

### Developer Advocate — Fictional Labs
-  · SWE
- https://jobs.example.test/fictional-labs/nowhere
- source: `ashby:fictional-labs`
- posted: 2099-01-01
- match: `backend` · Software Engineer · SWE · primary · title contains `developer`

### Frontend Developer — Fictional Labs
- Gotham · SWE
- https://jobs.example.test/fictional-labs/gotham
- source: `ashby:fictional-labs`
- posted: 2099-01-01
- match: `backend` · Software Engineer · SWE · primary · title contains `developer`

### Platform Engineer — Fictional Labs
- Remote, Australia · Platform
- https://jobs.example.test/fictional-labs/sre
- source: `ashby:fictional-labs`
- posted: 2099-01-01
- match: `sre` · Platform Engineer · Platform · secondary · title contains `platform engineer`

### Platform Engineer Cloud — Michael Page (client undisclosed)
- Technology · Platform
- https://www.michaelpage.com.au/job-detail/platform-engineer-cloud/ref/jn-000002
- source: `michaelpage`  **(no ad text — fetch it)**
- match: `sre` · Platform Engineer · Platform · secondary · title contains `platform engineer`

### Platform Engineer Storage — Invented Pty Ltd
- Hobart, TAS, AU · Platform
- https://jobs.smartrecruiters.com/InventedPty/900003
- source: `smartrecruiters:InventedPty`  **(no ad text — fetch it)**
- posted: 2099-01-01
- match: `sre` · Platform Engineer · Platform · secondary · title contains `platform engineer`

### Software Engineer Data — Exampleco
- Brisbane · SWE
- https://jobs.example.test/exampleco/waived
- source: `greenhouse:exampleco`
- match: `backend` · Software Engineer · SWE · primary · title contains `software engineer`

### Software Engineer Rail — Michael Page (client undisclosed)
- Technology · SWE · Permanent
- https://www.michaelpage.com.au/job-detail/software-engineer-rail/ref/jn-000001
- source: `michaelpage`
- match: `backend` · Software Engineer · SWE · primary · title contains `software engineer`

## Blocked (3)

Visa, citizenship or clearance signals found in the ad text.

- **Software Engineer Security** — Exampleco — requires Australian citizenship
  https://jobs.example.test/exampleco/security
- match: `backend` · Software Engineer · SWE · primary · title contains `software engineer`

- **Software Engineer COBOL** — Fictional Labs — COBOL
  https://jobs.example.test/fictional-labs/cobol
- match: `backend` · Software Engineer · SWE · primary · title contains `software engineer`

- **Platform Engineer Networks** — Invented Pty Ltd — requires an AU security clearance (citizens only)
  https://jobs.smartrecruiters.com/InventedPty/900001
- match: `sre` · Platform Engineer · Platform · secondary · title contains `platform engineer`

## Not reachable by the Sweep

- **LinkedIn** — browser · access: login wall · Unconfirmed · https://www.linkedin.com/jobs/search/
  - posting age reads like: 2 weeks ago
  - applicant count reads like: Over 100 applicants
  - rules: at most 100 applicants, posted under 14 days ago
- **Example Board** — browser · access: unknown · Unconfirmed
  - last swept: 2026-01-05
  - **problem**: blocked on 2026-02-01: Sign-in
  - Australia: https://jobs.example.test/search?where=Australia
  - rules: posted under 30 days ago
  - Use the site filter.
- **Careers** — manual · access: unknown · Unconfirmed · https://careers.example.test/
  - last swept: 2026-02-01
  - rules: posted under 30 days ago
- ~~Old Site~~ (disabled) · Unconfirmed
- Sources without a public API need the skill's WebSearch path. Record every one
  searched, and why any could not be (403, login wall, Cloudflare), in the hand-back.

