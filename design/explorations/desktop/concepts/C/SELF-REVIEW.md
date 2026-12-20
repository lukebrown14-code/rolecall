# C · Self-review

**What works.** The repeated slant gives the mark, document meter and Stats a shared character. Exact numbers carry the meaning. Reading stays quiet beside a bolder list, and the compact view still fits all six Drafts. A long title can truncate there but wraps in detail.

**What changed.** Initial 1280 × 800 capture clipped the latest note. Reduced vertical gaps and moved relative timing beside the date. Corrected radio alignment and moved the margin below large-text reading at the tested widths.

**Trade-offs.** Less comparison density than a full table. People may require a scroll. The meter's pair ordering may take learning. Reading position resets between applications. An action that moves a record can change selection. Check that transition with frequent keyboard users. One-mark-per-application Stats needs aggregation for large histories.

**Checks.** Inspected Chromium captures at 1440 × 900 and 1280 × 800, including dark, modal, focused and Stats states. Run `node check.cjs` on the exploration machine for captures and interaction checks. The test uses local Playwright and Chromium only. It exercises navigation, filtering, search recovery, edit validation, move warnings, notes, add, undo, build feedback, follow-up and larger text. No user study, assistive technology pass, full contrast audit, cross-browser or mobile testing.

**Sample limits.** Northline has the detailed writing. Other records have sparse previews. Document states assume Resume first. Historical transitions for the funnel are inferred. November response figures and reminders use the supplied cohort and seven-day period even after simulated edits. Dates support sample formats only. Move choices, editable fields, duplicate detection and settings are partial. Undo covers one data change, excluding appearance. Browser reload clears state. No production persistence, file validation, external AI or PDF operations.
