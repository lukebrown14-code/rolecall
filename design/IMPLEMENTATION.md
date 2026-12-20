# Desktop work lists

Implement the approved B record and C queue in the existing Go templates, CSS and HTMX handlers. Keep the current palette, native controls and reading preferences.

1. Test task placement, file readiness, Today selection and filter recovery against the current server.
2. Share the compact queue across the work lists. Keep Pipeline’s table and board independent. Surface due dates and ready packets without hiding upcoming events.
3. Move timing and the existing actions above the tabs. Preserve agenda links, editing, past steps, file provenance and manual submission.
4. Check keyboard focus, retry, Undo and disclosure state across swaps. Compare the live example workspace with the approved reference at desktop and narrow sizes, in both themes and at larger text.
5. Run repository checks and document evidence and limitations in [the report](implementation/REPORT.md).

The existing store and scheduler own eligibility and deadlines. No migration, new UI dependency or changes to workspace data formats are planned.

## Desktop review · seven P1 findings

Keep the approved work list, colours, typography, native controls and existing data rules. Use the 19 December review captures as the visual baseline.

1. F01 and F07. Reproduce the Undo selection race and lost Review focus. Coordinate live refresh with the restored record and focus the selected reading tab after Review.
2. F02. Pin a readable Application column, offer a wider comparison view and leave room for rows in short windows. Preserve the board, filters, selection and narrow pane switch.
3. F03 and F04. Require an explicit bulk destination and explain Applied. Mark only the displayed Profile destination as current.
4. F05 and F06. Reuse the shared field and button styles for backup, restore and interview controls. Keep each form's existing endpoints and validation.
5. Verify in disposable example workspaces with keyboard, theme, scaling, narrow-window and refresh checks. Run Go checks and record before and after evidence.

## Follow-up review · full application

Keep the compact queue, editorial typography, acid selection and local workflow. Use the post-P1 captures as the baseline for the next comparison.

1. Keep destinations reachable across widths. Start Board at its first stage and offer full-width comparison and explicit horizontal scrolling on both layouts.
2. Preserve the selected application, reading tab and keyboard focus through filtering, status changes, bulk selection and pane switches.
3. Keep form actions within reach, make discard a clear choice and distinguish empty, blocked, historic and ready states.
4. Clarify document provenance, Profile history, charts, settings and Help using the existing components and data.
5. Verify the affected journeys on isolated workspaces, compare captures, run repository checks and record the evidence and remaining limits.
