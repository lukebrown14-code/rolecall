# Rolecall compact desktop

**Approved design direction · 20 December 2026.** Start with the work and give the selected Application room to read. A warm queue, a single paper surface and a large company name carry the identity. Keep the next action within reach on the facts line.

Open the [offline reference](index.html) in a browser with this checkout intact. Choose Submitted, Today, Pipeline in Table or Board view, or Components. In Submitted, change the status, choose a row and expand Closed. The remaining controls illustrate layout. These are fictional desktop examples, independent of the Workspace.

[Tokens](tokens.css) define the values. [Reference styles](reference.css) show how to combine them. [Examples](reference.js) supply the content and interactions. The [current desktop specification](../../DESIGN.md) and [live component viewer](../components/README.md) still describe the shipped app. The live app uses the compact shell throughout, including Submitted, the full-width Pipeline and secondary workspaces. The offline examples illustrate representative states. The Status model and file rules stay in place.

## Overview

An Owner should be able to tell which company is open, what needs attention and where to read the evidence. Use consistent positions and a clear order of emphasis. Keep the global navigation still as records change.

| Screen | What belongs here | Composition |
| --- | --- | --- |
| Today | Work that needs attention across stages | Group the queue by timing. Start with due follow-ups. Keep scheduled events and ready packets accessible. Collapse expired unsent deadlines. |
| Leads | Opportunities under consideration | Give the job ad and Fit room in the record. Keep Dismissed and Filtered available as separate views. |
| Drafts | Applications the Owner has committed to and has yet to send | Show deadlines and file coverage. A Draft can still need both files. |
| Submitted | Sent Applications at their current Status | Active records first. Put Closed at the bottom, collapsed with a count. |
| Pipeline | Comparison across all Tracks and stages | Full width. Start with the Table. Keep Board available. |
| Search all | Matches across the Workspace, including people | Use the same record. Back restores the originating screen, filters, scroll and selection. |
| Stats | Reporting across Applications | Use the width for aligned comparisons. Distinguish current counts from ever reached. |
| Profile and Settings | Facts and preferences | Use a short directory and an editable sheet. The [Settings and Profile prototype](../settings/README.md) supersedes the pictures here. |

## Colors

| Token | Meaning | Pairing |
| --- | --- | --- |
| `--canvas`, `--paper` | Warm background and reading surface | `--ink` for primary text, `--quiet` for secondary facts |
| `--line`, `--edge` | Separators and subtle boundaries | Give controls a label or icon that remains legible without the border. |
| `--action`, `--hover` | Link, active tab and keyboard focus, then hover fill | Underline the active tab. Keep hover distinct from selection. |
| `--selection` | The open queue row | Pair with dark ink, `--selection-ink` for details and a left notch. Reserve this fill for selection. |
| `--sent`, `--interview`, `--offer`, `--preparing`, `--neutral` | Status accents | Use a dot and full text in lists. Only the record label needs the matching wash. |
| `--error` | A problem the Owner can fix | Explain the problem and place recovery beside it. |

The gallery uses light mode. The [desktop tokens](../tokens.css) define both themes. Dark mode uses warm charcoal, ivory text, a muted gold selection with a light notch and lighter blue actions. Preserve the notch, text and focus indicators in forced colours.

## Typography

Use the [bundled Hanken Grotesk](../../plugin/templates/fonts/OFL.txt) for controls, roles and data. Reserve Georgia with Liberation Serif fallback for the wordmark, company title and sustained reading. Use tabular numerals for dates and counts. Allow long names to wrap before reducing the type size.

| Role | Token | At 16px base | Treatment |
| --- | --- | --- | --- |
| Company in the record | `--display` | 56px | Regular serif, 1.04 line height |
| Screen title | `--page` | 34px | Bold sans |
| Role under company | `--role` | 20px | Regular sans |
| Content heading and queue company | `--heading`, `--company` | 19px, 18px | Bold sans |
| Body and tabs | `--body` | 16px | Regular, bold for current tab |
| Controls and supporting facts | `--control`, `--caption` | 15px, 14px | Regular or semibold |

## Layout

At 1280 × 800 the masthead occupies 76px. The 395px queue includes its gutters. The sheet ends 18px from the window edge. Use 28px vertical and 39px horizontal padding inside it. Leave 326px for submitted files. Give remaining width to the content.

1. Put the Rolecall mark, Today, Leads, Drafts, Submitted and Pipeline in order. Only Today has a global count. Keep Search all, Profile and More at the right. More holds Settings, Stats, Help, the theme and the last available Undo.
2. Keep the queue heading, summary, Filter, view, Track and sort above the scrolling rows. Keep Select in the footer. A row has a 36px company mark or monogram, company and status, role, then the most useful person, action or date.
3. Start the sheet with Status and Track opposite Edit, Move and expand. Follow with company, role and Job ad. Align date, person and a small outlined action on the next line. Let facts wrap as units.
4. Put Overview, Description, Fit, Gaps, Notes and Activity directly below. Preserve contextual tabs such as Interviews. Overview gives the left column to recent activity and the latest note. A single rule separates the file column.

The gallery preserves desktop proportions on small screens and scrolls horizontally. The app uses the [existing responsive rules](../../DESIGN.md). Stack files after content when space runs out. Switch between queue and record through 57rem. Keep the selection and return focus. Recheck 120% text, long roles and a narrow window with the real controls.

## Elevation and depth

Raise only the sheet and the active navigation item slightly. Use `--sheet-shadow` and `--control-shadow` respectively. Use fine rules between sections. Keep activity, notes, follow-up and files on the same surface.

## Shapes

Use the 7px label radius, 9px control radius, 11px selected row radius and 17px sheet radius. Use circles for status dots and initials. Keep icons simple and consistent. Give company marks subdued colour and a monogram fallback. No ornamental illustrations.

## Components

### Submitted and Closed

Submitted is a view of current Status. Applied is the narrower filter for applications awaiting a response. Use the [domain definitions](../../GLOSSARY.md) and the current Status, since history can include a submission that the Owner undid.

| Current Status | In Submitted | Placement |
| --- | --- | --- |
| Applied, Interviewing, Offer, Accepted | Yes | Active queue |
| Rejected, Withdrawn | Yes | Closed disclosure below active rows |
| Lead, Shortlisted, Draft, Dismissed, Filtered | No | Other views retain these records |

Count each Application once. In the example, five sent includes four active and one closed. The count stays visible when Closed is folded. Opening the group reveals history without changing the active record. Selecting a closed row shows the outcome and immutable files without a follow-up action.

**Reference behaviour for edge cases.** A specific Rejected or Withdrawn filter shows matches directly. A filter with zero matches offers Clear filters and clears the previous record. Folding a selected closed row returns to a visible active record. With only closed results, keep their count and disclosure accessible. Hide the disclosure if there are none.

### Record actions and files

- Keep Record follow-up beside the facts. Use the same space for interview preparation or an offer decision. Avoid a second task heading, banner or filled call to action.
- Lead with the dated, read-only submitted copies. Offer Read and Download for each available file. Fold working copies only when the app has verified that every relevant file matches. Keep changed or missing files visible.
- Keep file coverage, Ready and the Owner's confirmation of submission separate. Recording a submission or follow-up sends nothing externally.
- Preserve focus after a save. Block duplicate actions while saving, keep edits on failure and put Retry beside the error. Name the action Undo will reverse. Respect reduced motion.

### Pipeline

Use one result set for Table and Board. Default to active Applications. Include inactive adds Closed, Dismissed and Filtered. Preserve search, Track, sort, selection and scroll on return from a record. Restore an explicit Table or Board choice.

| Default column | Content |
| --- | --- |
| Application | Company and role together, with the mark |
| Stage | Dot and label using the existing Pipeline stage mapping |
| Fit | Current rating or Unrated |
| Next step | One concrete action with the person when relevant |
| When | The action time, interview time or labelled closing date. Show No deadline when useful. |

Columns can reveal Track, Interest, Salary, Arrangement, Deadline and Source. Avoid repeating unknown values down the table. On Board, show a stage count and compact cards with the same action and date. Keep Move in the card menu. Preserve a keyboard route for every action.

## Do and avoid

- Use position and type to distinguish information. Avoid turning metadata into a row of badges.
- Keep the open row, keyboard focus and batch selection visibly distinct. Use a 3px focus ring, dark on yellow. Aim for 35px controls with at least a 24px target.
- Verify 4.5:1 contrast for body text and 3:1 for large type and meaningful graphics. Check error, empty, loading, disabled and selected states alongside the normal view.
- Use the live component viewer to check the implementation. Keep the fictional gallery independent of production styling and Workspace data.

Run `node design/compact/verify.cjs` from the repository root with the [existing Playwright setup](../engine.cjs) to check this reference offline.
