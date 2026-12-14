# C1 · Self-review

**Strengths.** The same spread supports reading, checking the week and jumping to tomorrow’s conversation. Existing editorial type, document meters and keyboard navigation carry through. Focus mode recovers the vertical space.

**Costs.** The week consumes roughly a tenth of the window and can be sparse. Some long titles truncate in the index. Opening a calendar item clears list filters. The global calendar remains visible even when search results are empty. Check whether this independence is useful or confusing. Test the two event glyphs and date correction wording with users.

**Refinement.** Initial captures had inconsistent vertical alignment across days. I aligned date figures, added a legend, attached the agenda to the chosen day and corrected a stretched Edit checkbox. The tests check dialog position and checkbox width.

**Checks.** Run `node check.cjs` on the exploration machine with the local Playwright package and Chromium. Captured 1440 × 900 and 1280 × 800. Inspected workspace, compact, dark and agenda captures and a scaled overview of focus, edit, move and stats. Exercised date correction and undo, cross-view jumps, week boundaries, empty states, search, filtering, sort, add, edit validation, notes, build, follow-up, move warning, larger text and dark mode. No user study, screen reader test, contrast audit or cross-browser coverage.

**Simulation.** Northline carries detailed content. Other entries are sparse. Builds use a timer. No files, programs, Harness, downloads or network calls run. Profile, settings and transition choices are partial. One data change can be undone. Preferences and edits reset on reload. Document order assumes Resume first. Funnel histories are inferred. November response rate and reminders use the fixed sample period. The calendar spans 52 weeks from 14 Dec 2026 and interprets short dates as upcoming. Date parsing and free-text reminders only cover sample formats.
