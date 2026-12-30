# Desktop decision log

## Compact desktop · 20 December 2026

The owner approved the [compact design direction](compact/README.md) for the Desktop app. Keep the warm queue and editorial company name. Move routine follow-up into the facts line to give Overview more room. Add Submitted between Drafts and Pipeline, with Closed collapsed at the bottom. Pipeline opens as a table.

The [offline examples](compact/index.html) use separate [tokens](compact/tokens.css). The Desktop app uses the shared [desktop tokens](tokens.css). The work list entries below describe earlier versions.

## Work lists · 20 December 2026

The owner requested the previous left-hand style. Restore the original queue width, filter spacing, row typography and Today headings. Keep the record task strip, keyboard behaviour and Pipeline comparison controls.

## Work lists · 19 December 2026

The owner chose B’s record with C’s compact queue and approved implementation. The task stays above the reading tabs. The queue gives more width to a role by placing it below the employer and stage. Due dates remain visible beside the task. Keep scheduled events visible and group less urgent sections under More from Today. The existing Pipeline table and board retain their layouts. See the [implementation report](implementation/REPORT.md).

## Original baseline

**Approved · 14 December 2026.** The owner approved the comprehensive C1 desktop design after reviewing the consolidated package. This covers the [reference](approved/index.html) and the design decisions below. Production changes, storage and architecture require separate decisions.

| Area | Choice | Evidence | Why and cost | Status |
|---|---|---|---|---|
| Identity | C1 editorial composition with precise functional controls | Owner selected revised [C1](explorations/desktop/concepts/C1-clean/index.html), [original rationale](explorations/desktop/concepts/C1/RATIONALE.md) | Serif company names aid orientation. Dense records need careful wrapping. | Approved |
| Calendar and shortcuts | Remove calendar banner, custom shortcuts and shortcut legends. Keep date drill-down and ordinary keyboard access. | Owner revision of C1 | More room to read. Dates provide the route to an agenda. | Rejected banner and custom shortcuts |
| Entry | Today selects first due item on each entry. Advance once and name the company on completion. | Owner answer after [files](explorations/desktop/concepts/C1-files/index.html) critique, [refined](explorations/desktop/concepts/C1-refined/index.html) | Dependable starting point costs prior Today selection. | Approved |
| Dates | Validate calendar dates, preview the year, distinguish past dates. Collapse expired drafts below Today. | Owner selected all five findings in both reviews, [daily](explorations/desktop/concepts/C1-daily/index.html) | Protects upcoming work. Expired drafts take one extra click. | Approved |
| Deadlines | Also group expired unsent leads there | Daily sample | Same rule for unsent closing dates. Can hide leads that still accept applicants. | Approved |
| Status | Ask Keep, Reschedule or Clear on every affected move, including closure. Keep close reason separate in Stats. | Owner appointment choice and second critique response | An extra decision prevents silent loss. A retained booking can outlive a rejection. | Approved |
| Editing | Preserve inline values across reading, focus and record changes. Restore focus after cancellation. | Owner included lost edits and focus in scope | Less retyping. Temporary edits need visible ownership. | Approved |
| Materials | Manual attachments and rendered Markdown. No AI action, generation or PDF building in desktop | Owner instructions, [files](explorations/desktop/concepts/C1-files/index.html) | Owner controls what is sent. External submission remains manual. | Approved |
| History | Confirm externally sent files. Dated immutable snapshot, matching working copies collapsed | Owner’s file history and identical-copy choices | Less duplication. Replacing a matching file requires disclosure. | Approved |
| Shell | Today, Leads, Drafts, Submitted, Pipeline, Search all and Profile. More contains Settings, Stats, Help and the theme | Owner’s navigation answer, [selected base](explorations/desktop/concepts/C1-nav/index.html) | One extra click for occasional tools keeps daily work direct. | Approved |
| Recovery | Keep current view, identify affected application on Undo | Owner’s navigation answer | Selection can change if an item leaves the current results. | Approved |
| Secondary details | Only Today has a header count. Show Filter persistently. Keep one named Undo under More after feedback fades. | Navigation critique and selected base | Stable search position. Older edits have no undo stack in this example. | Approved |
| Coverage | Count files attached, with explicit Resume only. Reserve “Ready” for the existing built-document rule. | [Glossary](../GLOSSARY.md), reference wording refinement | Avoids a false promise about document readiness. Requires an implementation decision about accepted formats. | Approved |
| Fit and accessibility | Keep C1 colours and type. Share CSS, align field pairs, show date errors at source, support reduced motion and narrow layouts. | Reference render checks and [component examples](components/index.html) | More wrapping and scrolling at 120% text. | Approved |

No elements were requested from A, B or C2. No alternatives were merged. The original [comparison](explorations/desktop/report/REPORT.md) and [independent review](explorations/desktop/reviews/design-review-report.html) describe the exploration, not approval of this package.

## Comprehensive pass · approved additions

The owner requested full coverage after the first consolidation. Production contracts remain unchanged.

| Area | Source and approach | Rationale and trade-off | Status |
|---|---|---|---|
| Scope | [Desktop ADRs](../docs/adr/) (ADR-0010, ADR-0013) and [capability register](COVERAGE.md). Full desktop workflows cover the Workspace contract. | Prevents a desktop screenshot from being treated as parity evidence. Capabilities are verified against the real core. | Approved |
| Reports | Existing Stats and [reporting rules](../internal/reporting/). Funnel and cohort beside weekly activity and Track comparison. | A common frame reduces scrolling. Counts must use effective histories, including skipped steps. | Approved |
| Secondary navigation | Profile and Settings share a left directory inside their own pages. Settings has nine pages in two groups, Your search and This computer, and shows each page’s value in the directory. | Retains the primary tabs. Secondary views spend width on local navigation. | Approved |
| Changing settings | Settings change where they are shown, with a control that fits each one. Choices save at once with Undo beside them. | [Settings and Profile prototype](settings/README.md), chosen by the owner on 29 December 2026 | A page of controls is taller than a list of rows. The directory’s values make up for it. | Approved |
| AI guardrails | A saved mode has no Undo, unlike other settings. A looser mode needs **Accept the risk** in a warning first; a stricter one saves at once. [ADR-0024](../docs/adr/0024-guardrails-on-what-a-client-may-change.md), asked for in #492. | Undoing a stricter mode would loosen it without the warning. The Owner changes a slip back with the buttons. | Approved |
| Editing a job | Each job, project and course has its own box. Its menus open and save on their own. | [Settings and Profile prototype](settings/README.md), asked for by the owner on 29 December 2026 | A long history is a long page. Closed menus keep each box short. | Approved |
| Selection | Bulk behaviour. Explicit Select mode, checkboxes, one review and scoped Undo. | Adds one click but separates reading a row from selecting it for a batch. | Approved |
| Narrow windows | 800 × 640 inspection showed only a fragment of a queue row. Use a pane switch through 57rem. | A second click buys usable filters and records at small heights. | Approved |
| Recovery | First run, [file monitoring](../internal/watch/) and [workspace model](../docs/reference/SCHEMA.md). Named errors, explicit discard and per-file decisions. | Prioritise retaining drafts. Host recovery paths remain simulations. | Approved |
| Native hosting | [Browser-first ADR](../docs/adr/0012-go-only-desktop-with-htmx.md). Use system chrome, conditional geometry restore and native dialogs. | No second visual identity. Requires separate approval and OS testing. | Approved |
| Accessibility | Keyboard, forced-colour and narrow-viewport checks. Add selection underlines, forced system borders and accessible control names. | Preserve cues when decorative colour disappears. Assistive technology review is still required. | Approved |
