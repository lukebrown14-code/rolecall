# Desktop decision log

**Approved · 14 December 2026.** The owner approved the comprehensive C1 desktop design after reviewing the consolidated package. This covers the [reference](approved/index.html) and the design decisions below. Production changes, storage and architecture require separate decisions.

| Area | Choice | Evidence | Why and cost | Status |
|---|---|---|---|---|
| Identity | C1 editorial composition with precise functional controls | Owner selected revised [C1](../docs/design/desktop/concepts/C1-clean/index.html), [original rationale](../docs/design/desktop/concepts/C1/RATIONALE.md) | Serif company names aid orientation. Dense records need careful wrapping. | Approved |
| Calendar and shortcuts | Remove calendar banner, custom shortcuts and shortcut legends. Keep date drill-down and ordinary keyboard access. | Owner revision of C1 | More room to read. Dates provide the route to an agenda. | Rejected banner and custom shortcuts |
| Entry | Today selects first due item on each entry. Advance once and name the company on completion. | Owner answer after [files](../docs/design/desktop/concepts/C1-files/index.html) critique, [refined](../docs/design/desktop/concepts/C1-refined/index.html) | Dependable starting point costs prior Today selection. | Approved |
| Dates | Validate calendar dates, preview the year, distinguish past dates. Collapse expired drafts below Today. | Owner selected all five findings in both reviews, [daily](../docs/design/desktop/concepts/C1-daily/index.html) | Protects upcoming work. Expired drafts take one extra click. | Approved |
| Deadlines | Also group expired unsent leads there | Daily sample | Same rule for unsent closing dates. Can hide leads that still accept applicants. | Approved |
| Status | Ask Keep, Reschedule or Clear on every affected move, including closure. Keep close reason separate in Stats. | Owner appointment choice and second critique response | An extra decision prevents silent loss. A retained booking can outlive a rejection. | Approved |
| Editing | Preserve inline values across reading, focus and record changes. Restore focus after cancellation. | Owner included lost edits and focus in scope | Less retyping. Temporary edits need visible ownership. | Approved |
| Materials | Manual attachments and rendered Markdown. No AI action, generation or PDF building in desktop | Owner instructions, [files](../docs/design/desktop/concepts/C1-files/index.html) | Owner controls what is sent. External submission remains manual. | Approved |
| History | Confirm externally sent files. Dated immutable snapshot, matching working copies collapsed | Owner’s file history and identical-copy choices | Less duplication. Replacing a matching file requires disclosure. | Approved |
| Shell | Today, Leads, Drafts, Pipeline and Search all. More contains Stats, Profile and Settings | Owner’s navigation answer, [selected base](../docs/design/desktop/concepts/C1-nav/index.html) | One extra click for occasional tools keeps daily work direct. | Approved |
| Recovery | Keep current view, identify affected application on Undo | Owner’s navigation answer | Selection can change if an item leaves the current results. | Approved |
| Secondary details | Only Today has a header count. Show Filter persistently. Keep one named Undo under More after feedback fades. | Navigation critique and selected base | Stable search position. Older edits have no undo stack in this example. | Approved |
| Coverage | Count files attached, with explicit Resume only. Reserve “Ready” for the existing built-document rule. | [Glossary](../GLOSSARY.md), reference wording refinement | Avoids a false promise about document readiness. Requires an implementation decision about accepted formats. | Approved |
| Fit and accessibility | Keep C1 colours and type. Share CSS, align field pairs, show date errors at source, support reduced motion and narrow layouts. | Reference render checks and [component examples](components/index.html) | More wrapping and scrolling at 120% text. | Approved |

No elements were requested from A, B or C2. No alternatives were merged. The original [comparison](../docs/design/desktop/report/REPORT.md) and [independent review](../docs/design/desktop/reviews/design-review-report.html) describe the exploration, not approval of this package.

## Comprehensive pass · approved additions

The owner requested full coverage after the first consolidation. Production contracts remain unchanged.

| Area | Source and approach | Rationale and trade-off | Status |
|---|---|---|---|
| Scope | [Desktop ADR](../docs/adr/0010-desktop-app-and-lite-tui.md) and [capability register](COVERAGE.md). Full desktop workflows coexist with the current TUI. | Prevents a desktop screenshot from being treated as parity evidence. Existing workflows remain available until verified. | Approved |
| Reports | Existing Stats and [reporting rules](../internal/reporting/). Funnel and cohort beside weekly activity and Track comparison. | A common frame reduces scrolling. Counts must use effective histories, including skipped steps. | Approved |
| Secondary navigation | Profile and Settings share a left directory inside their own pages. [Settings source](../internal/ui/settings/settings.go) supplies six groups, plus Appearance. | Retains the four primary tabs. Secondary views spend width on local navigation. | Approved |
| Selection | [Bulk behaviour](../internal/ui/bulk.go). Explicit Select mode, checkboxes, one review and scoped Undo. | Adds one click but separates reading a row from selecting it for a batch. | Approved |
| Narrow windows | 800 × 640 inspection showed only a fragment of a queue row. Use a pane switch through 57rem. | A second click buys usable filters and records at small heights. | Approved |
| Recovery | [First run](../internal/ui/setup.go), [file monitoring](../internal/watch/) and [workspace model](../SCHEMA.md). Named errors, explicit discard and per-file decisions. | Prioritise retaining drafts. Host recovery paths remain simulations. | Approved |
| Native hosting | [Browser-first ADR](../docs/adr/0012-go-only-desktop-with-htmx.md). Use system chrome, conditional geometry restore and native dialogs. | No second visual identity. Requires separate approval and OS testing. | Approved |
| Accessibility | Keyboard, forced-colour and narrow-viewport checks. Add selection underlines, forced system borders and accessible control names. | Preserve cues when decorative colour disappears. Assistive technology review is still required. | Approved |
