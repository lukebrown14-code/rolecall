# Desktop design handoff

**Compact desktop · 20 December 2026.** See the [compact desktop guide](compact/README.md) and [offline examples](compact/index.html) for the approved direction. For the current implementation, see the [live component viewer](components/README.md). The package below records the earlier baseline.

**Desktop design approved · 14 December 2026.** The selected baseline is [C1 Navigation](explorations/desktop/concepts/C1-nav/index.html). The [decision log](DECISIONS.md) records the approved choices and their rationale. No production work is authorised by this document.

## Inspect offline

Open [the application](approved/index.html), [the state browser](states.html) or [the component reference](components/index.html) in Chromium with the design folder intact. All load [tokens](tokens.css) and [shared primitives](primitives.css). See the root [desktop specification](../DESIGN.md) for dimensions, keyboard behaviour, style and governance. Use fictional files only. Reload resets state and attachments. The example date is 14 December 2026.

Try recording Arc & Vale’s follow-up. Open More → Profile, then More → Undo last change. Profile stays open and the confirmation names Arc & Vale. Return to Today and inspect Relay House → Move. Then open Drafts → Northline, attach a cover letter and use “I’ve applied” to inspect the submitted copy. Replacing the working draft leaves the original readable.

## Visual evidence

[All captures](approved/screenshots/) use width-prefixed filenames. The table links representative paired states. Standard text uses the light theme unless indicated.

| State | 1280 × 800 | 1440 × 900 | Inspect |
|---|---|---|---|
| Today | [Compact](approved/screenshots/1280-today.png) | [Comfortable](approved/screenshots/1440-today.png) | First due, contact, matching copies |
| Navigation | [More](approved/screenshots/1280-more.png) | [Undo](approved/screenshots/1440-undo.png) | Action name, stationary search |
| Work lists | [Leads](approved/screenshots/1280-leads.png) | [Drafts](approved/screenshots/1440-drafts.png) | Fit, attachment fraction, due date |
| Schedule | [Expired](approved/screenshots/1280-expired.png) | [Move](approved/screenshots/1440-appointment.png) | Past deadlines, appointment decision |
| Reading | [Job description](approved/screenshots/1280-jd.png) | [Gaps](approved/screenshots/1440-gaps.png) | Lists, quotes, paragraphs |
| Submission | [Confirmation](approved/screenshots/1280-confirm.png) | [History](approved/screenshots/1440-history.png) | Actual sent files and replacements |
| Sent applications | [Pipeline](approved/screenshots/1280-pipeline.png) | [Stats](approved/screenshots/1440-stats.png) | Close reason distinct from appointment |
| Appearance | [Dark](approved/screenshots/1280-dark.png) | [Dark](approved/screenshots/1440-dark.png) | Selected text, cobalt action and dividers |
| 120% | [Compact](approved/screenshots/1280-large.png) | [Comfortable](approved/screenshots/1440-large.png) | Timing above reading |
| Components | [Light](approved/screenshots/1280-kit.png) | [Dark](approved/screenshots/1440-kit-dark.png) | State samples and editable controls |

Additional 1280 captures show [empty results](approved/screenshots/1280-empty.png), [invalid date](approved/screenshots/1280-error.png) and [extreme text](approved/screenshots/1280-stress.png). The last intentionally uses exaggerated strings. Review them for clipping and discoverability, not preferred copy length.

## Implementation sequence and invariants

Use the product [glossary](../GLOSSARY.md), [file contract](../docs/reference/SCHEMA.md) and [specification](../docs/reference/spec.md) for behaviour. These mappings identify existing product capabilities, not an architecture prescription.

| Order | Reference family | Current responsibility | Acceptance scenario |
|---|---|---|---|
| 1 | Palette, type, rules, focus, button, field, dialog | UI theme and forms | Test both themes, keyboard-only operation, reduced motion and 120% size. Focus remains visible on paper, yellow and action fills. |
| 2 | Header, More, queue, filter, search and reading tabs | UI chrome, lists, detail and filters | Filter Drafts by Track, find Relay House globally, then return. Restore the Drafts filter and tab. Re-enter Today on first due every time. |
| 3 | Dates, reminders, status, activity and recovery | Schedule, forms and UI feedback | Reject 31 Feb in both editors. Keep 13 Dec in the displayed year. Try each booking decision, including rejection. Preserve history and the separate close reason. Undo from another view without navigating away. |
| 4 | Markdown, attachment slots, coverage and submitted records | Existing workspace documents, detail, Profile and explicit Resume only | Read JD, gaps and notes as formatted content. Refuse empty files. Confirm outside submission through either route. Preserve the submitted original across same-name edits. |
| 5 | Stats, Profile and Settings | Reporting, schedule, Profile and Settings | Separate current and ever-reached counts. Use the real eligibility window. Keep the general CV distinct from per-application materials. |

The owner controls Status. Follow-up due is a time-based reminder. Use the actual scheduling and reporting rules for business decisions. The prototype’s sample IDs, historical November values, fixed date, simulated hints and file counts cannot define those rules.

## Verification record

Run from the repository root with Node, an existing Playwright installation and Chromium (or WebKit, below). The scripts use this workstation’s existing paths. Set PLAYWRIGHT_PATH to the Playwright package directory and CHROMIUM_PATH to the executable elsewhere. They regenerate reference screenshots only.

- [Workflow checks](check.cjs) — `node design/check.cjs` at 1440 × 900 and 1280 × 800. Covers navigation, stationary Search, one-step Undo, focus and drafts, dates, Track, attachments, filename collisions, Markdown safety samples, history and Stats.
- [Presentation checks](verify.cjs) — `node design/verify.cjs` at both sizes plus 1024 × 768. Checks major container overflow, long text, empty and error states, initial keyboard focus, More traversal, dialog dismissal, both component themes and larger text. Samples under reduced motion check transition durations in the showcase.
- Measured direct colour pairs from computed browser values. Light / dark ratios were 16.22 / 14.39 for body on paper, 5.49 / 8.81 for muted on queue, 7.62 / 8.09 for action against paper and 6.80 / 8.34 for errors on paper. Selection ink on yellow was 13.15 in both. Lowest of sixteen tested combinations was 5.49.
- Visual inspection retained C1’s proportions and hierarchy. The edit form initially placed the error below the fields and clipped the commit button at compact height. Aligning field pairs, shortening form spacing and linking the error to its date fixed the tested case. Narrow layouts and extreme names still require vertical scrolling.
- **Engine.** Every script reads `ROLECALL_BROWSER` (`chromium`, the default, or `webkit`) through [engine.cjs](engine.cjs). `PLAYWRIGHT_PATH` and `CHROMIUM_PATH` still apply. WebKit uses Playwright's own build (`npx playwright install webkit`) and writes screenshots to a temp folder, so the committed Chromium captures are never replaced. The native app renders with WebKit on Linux and macOS, so run `ROLECALL_BROWSER=webkit node design/check.cjs` (and the others) before a release.
- [Running-app check](app.cjs) loads Today, Leads, Drafts, Pipeline, Search all, a record, Stats, Profile and Settings of the real app, in light and dark at 1280 × 800. It fails on console errors, page errors, failed requests, HTTP 400+ responses and sideways page scroll, and saves screenshots to a temp folder (`ROLECALL_SHOTS` overrides it). Run it against a copy of the Test Workspace, because the app can write:

  ```
  cp -r fixtures/workspace /tmp/rc-ws
  go run ./cmd/rolecall --browser --no-open --dir /tmp/rc-ws   # prints the sign-in URL
  ROLECALL_APP_URL='<that URL>' node design/app.cjs                          # Chromium
  ROLECALL_APP_URL='<that URL>' ROLECALL_BROWSER=webkit node design/app.cjs  # WebKit
  ```

  It checks the rendering the browser mode serves, not the native window chrome.
- **WebKit availability.** Playwright's WebKit runs on Ubuntu 24.04 and macOS. It does not launch on Arch Linux ARM (checked on aarch64): its MiniBrowser needs `libicu*.so.74` and `libxml2.so.2`, and Arch ships ICU 78 and `libxml2.so.16`. No WebKit run has been recorded yet, so there is no list of Chromium/WebKit differences. Record each one here, or fix it, after the first run on Ubuntu or macOS. No CI job runs it.
- These are local Chromium checks by default. No screen reader, alternate rendering engine, native host, 200% zoom, full accessibility certification or independent audit was performed. System fonts, native widgets and platform scaling can change the fit.

## Decisions before release

1. Preserve **attachment coverage** as a separate desktop indicator, as approved in the [decision log](DECISIONS.md). The existing Ready rule still requires built documents. No file schema or readiness behaviour has been changed.
2. Before implementation, agree on allowed formats, ownership, retention and recovery for historical submissions. The example accepts PDF, DOC, DOCX, ODT, RTF, TXT, MD and Markdown by extension. It reads text and Markdown locally. Other formats download. File-picker checks are illustrative. A durable archive, portable paths and privacy controls are unresolved.
3. The reference uses one in-memory Undo, basic Markdown, fixed fictional records and a sample Settings surface. No real submission, AI workflow, network service, scheduled processing, persistent Workspace changes or operating-system integrations are included. Bulk changes operate on sample records only. The showcase simulates loading, buttons and local data independently. Real I/O delays, concurrent edits, missing files and permission errors require validation in implementation.
4. The approved reference is ready for design-implementation when separately authorised. Resolve any required architecture, dependency or schema changes separately with the owner.

## Comprehensive review supplement

Start with the [state browser](states.html) for recovery and alternate windows, [capability register](COVERAGE.md) for functional mapping, and [screens and interactions](../DESIGN.md) for the host design contract. The [screen examples](approved/workspace.js) share the application styles and data. Open the whole design directory locally so sibling assets resolve.

| Area | Reference evidence | Implementation check |
|---|---|---|
| Report | [Overview](approved/screenshots/1280-report.png) · [Enlarged dark](approved/screenshots/1440-report-large-dark.png) | Can you distinguish submitted, counted and responded? Compare to [older reporting responsibilities](../internal/reporting/). |
| Profile | [First run](approved/screenshots/1280-first-run.png) · [Contact](approved/screenshots/1440-profile.png) | Edit Contact separately from claims and evidence. Files remain local. |
| Settings | [Rules](approved/screenshots/1280-rules.png) · [Sources](approved/screenshots/1440-source.png) · [Tracking](approved/screenshots/1280-tracking-large-dark.png) | Check setting origin, invalid values, in-use Tracks and rename impact. |
| Record tools | [Ad](approved/screenshots/1280-facts.png) · [Files](approved/screenshots/1440-files.png) · [Batch](approved/screenshots/1280-batch.png) | Confirm filtered scope, affected appointments, externally sent materials and Undo. |
| Recovery | [Conflict](approved/screenshots/1280-state-conflict.png) · [Partial save](approved/screenshots/1280-state-partial.png) · [Failure](approved/screenshots/1440-state-failure.png) | Check the first safe action and which data survives. Most retry actions are demonstrations. |
| Accessibility | [Tight window](approved/screenshots/800-today.png) · [Forced colours](approved/screenshots/1280-contrast.png) · [State browser](approved/screenshots/1280-gallery.png) | Confirm that losing fill or the simultaneous list preserves orientation. |

### Additional checks and limits

- Run [extended journeys](comprehensive.cjs) with `node design/comprehensive.cjs`. It covers two desktop sizes, dirty dismissal, bulk review and Undo, Profile, settings validation, contact setup, Track guards, Stats, import preview, application tools and recovery examples.
- Run [window checks](window.cjs) with `node design/window.cjs`. Six states × five viewport sizes × two themes × two text sizes gives 120 combinations. Assertions cover horizontal overflow in major containers. A separate journey checks the narrow list, selection and widening. The 640 × 400 viewport approximates a tight content area. It does not exercise actual 200% browser zoom.
- Run [access checks](access.cjs) with `node design/access.cjs`. Chromium accessibility snapshots, control-label presence and duplicate-ID checks cover 13 examples. Modal focus return and active underlining under forced colours are exercised separately. These are targeted checks, not proof of assistive technology compatibility.
- The initial 800 × 640 stacked queue left too little space to read a row. A single visible pane now replaces it. A hidden duplicate Track select on Stats was removed. The Profile tools column now remains grouped at 120%. Forced colours preserve active navigation with underlining. Recheck on the chosen host with real fonts, locale and window controls.

### Implementation boundaries

The approved design includes the narrow list/detail switch, secondary workspace layout and bulk review model. Resolve every simulated or specified row in the capability register, including real scheduling and history, external editor invocation, safe writes, historical file ownership, first-run configuration and recovery. Validate native window geometry, mobile exclusions, keyboard-only and screen-reader use on the target operating systems. No host, configuration, schema, dependency or product-code changes are included.
