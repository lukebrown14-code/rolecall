# Job search, job boards and Tracks

Workspace search settings live in `rolecall.sqlite` and travel with backups. Configure them under **More › Settings** (`Your search`) so Sweeps and AI discovery keep only roles you can take.

## Tracks and target roles

A **Track** groups similar roles you pursue from one Profile, such as `SWE` and `Platform`. Manage Tracks under **More › Settings › Tracks**:

- **Override search defaults:** Each Track inherits your global **Job search** location, work arrangement, salary, Sources, and criteria until you override a category on that Track's page.
- **Target roles and positioning:** Define target role families (titles, search terms, supporting evidence, and gaps) plus Track positioning (emphasis, tone, and restrictions) that guide tailored Documents.
- **Pause, rename, or remove:** Pause a Track to exclude it from Sweeps while keeping its Applications visible. Renaming updates every Application on that Track in one transaction (without Undo); removal requires zero Applications and zero target roles on the Track.

## Search area and work arrangements

Under **More › Settings › Job search**, set **Places** (countries, regions, states, or cities such as `Australia` or `Melbourne`), an optional **Preferred place** (boosts matching roles in Sweep and Lead ordering without dropping others), work arrangements (`on-site`, `hybrid`, `remote`), visa limits, and minimum Fit/Interest thresholds.

| Remote rule | Which remote roles pass |
| --- | --- |
| `in-places` *(default)* | Remote roles naming a configured Place or no recognised place |
| `in-country` | Also keeps remote roles open to the country or region containing any configured Place |
| `anywhere` | Every remote role, regardless of location |
| `no` | Excludes remote-only roles outside your configured Places |

## Job boards (Sources)

Under **More › Settings › Job boards**, enable, test, or add Sources of three kinds:

- **`api`:** Public board platforms fetched automatically by `run_sweep` (`greenhouse`, `ashby`, `lever`, `smartrecruiters`, `michaelpage`) with a list of company board targets.
- **`browser`:** Sites your AI client searches in a browser (such as LinkedIn or Seek), optionally carrying a `{location}` `search_url` template, posting-age format, and per-board applicant cap.
- **`manual`:** Boards you or your AI client search by hand and log with `record_manual_search`.

### When each board was searched

Each row shows when the board was last searched, how many jobs passed your rules, and one label:

| Label | Meaning |
| --- | --- |
| **Checked by Rolecall** | Rolecall read every board of this `api` Source in full at the last Sweep |
| **Unconfirmed** | You have not compared a search with the site, or Rolecall has not read every board in full |
| **Confirmed by you**, with a date | You compared a search with the site and it matched |
| **Check again** | You confirmed it over 30 days ago, or its address, search link or type changed since. If Rolecall reads it now, a full Sweep clears this |

Until you add a board, Rolecall searches its default boards. Your first board starts your own list, which replaces them all, so add every board you want to keep.

To confirm a board your AI client searches:

1. Select **Check this source**. Rolecall shows the last recorded search and the jobs reported.
2. Open the results link and compare. Rolecall names the site the link goes to.
3. Choose **It matches** or **Jobs are missing**. **Jobs are missing** makes the board **Unconfirmed**.

A search needs a results link before you can confirm it. If there is none, ask your AI client to search again and record it. The link must be on the board's own site: the same host as its address or search link, or a subdomain such as `au.` in front of it. A board of your own with no address saved needs one first; Rolecall knows the addresses of the default Seek and LinkedIn. Only you can confirm a board; your AI client cannot, whatever your AI guardrails allow. If you change a board's address and undo it, the board still needs another check.

A blocked, skipped, failed or partial search shows as a problem on the row and keeps the last successful date and count. The Sweep report lists the same label for each Source.

### Access checks and changes

Use **Check access** on a board row to test live reachability (`works`, `403`, `login wall`, or `cloudflare`). Adding or enabling a Source over MCP requires `confirmed: true` from an explicit Owner request.

## Listing limits and blockers

- **Listing limits** (**More › Settings › Listing limits**): Set maximum posting age (`max_posting_age_days`), deadline warning window (`expiry_warning_days`, default 5), contract length warning (`max_contract_months`), and how to treat ambiguous age labels such as `"1mo ago"` (`keep` or `discard`). Changing limits leaves saved Leads untouched until your AI client previews `check_rules` and you approve `apply_rules` (dismissed roles move to **Leads › Filtered**, where restoring one sets `filter_overruled` permanently).
- **Blockers:** Built-in ad-text blockers flag citizenship, security clearance, permanent residency, no sponsorship, and unrestricted work-rights requirements. Custom whole-word terms or [RE2](https://github.com/google/re2/wiki/Syntax) `[pattern, label]` pairs in `blockers` (and opt-outs in `drop_default_blockers`) are read-only in **Job search** and updated via `update_settings`; run `rolecall doctor` to verify RE2 syntax.
