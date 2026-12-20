# Existing product and shared test matrix

Inspected the running Go TUI at 150 × 45 with fixtures/workspace. A selected Lead has a parallel preview, next action, separate document steps and timeline. A malformed record can coexist with readable rows. The text truncates in the two-column terminal. Fixed key legends, width-dependent hiding, numbered tabs and modal keyboard entry are choices of medium. Preserve batch efficiency, visible selection, keyboard access, error recovery and continuity when moving through long documents. There is no evidence here from user testing.

Sources at ae58505 include GLOSSARY.md, docs/reference/spec.md, internal/ui/{rows,move,fields}.go, internal/ui/theme/theme.go and internal/store. Colour roles pair with words or glyphs. Keep 4.5:1 body text and 3:1 meaningful control boundaries as design targets. Documents count Written and Built once each per Resume and Cover letter except Resume only. JD and Gaps are inputs. Warn before marking incomplete documents Applied. Offer undo, optional close reason, separate manually Dismissed and rule Filtered, and keep Follow-up due distinct from a dated next step. Profile holds facts and CVs. The Owner's external Harness handles AI. Open Harness is planned. Research can live in Notes. Dedicated company records would be new.

## Shared sample

- workspace.png at 1440 × 900 light and compact.png at 1280 × 800 light. Northline selected. Let the layout serve your concept.
- detail.png, edit.png, move.png, stats.png at 1440 × 900 light. Same Northline record, edit form, Move choice and Stats across all Tracks respectively.
- dark.png at 1280 × 800 dark with Northline selected.
- Include reachable Add and Edit, notes, activity, JD/Fit, documents, deadlines, follow-up, Profile and Settings. Preserve access to existing capabilities in design even where simulated. Include search by company/title, Track, sort, keyboard, empty search recovery, malformed or validation errors. Document the limits of the sample.
- Data columns in records.json are company, title, Track, Status, Fit, ready steps of four, timing or reason.
- Review for originality, playful function, typography and composition, desktop interaction, hierarchy, speed, accessibility, density, feedback quality, component consistency, daily comfort and avoidance of generic patterns.

## Evidence and assumptions

Five PNGs in references/ are browser renderings of actual tmux pane text using the repository fixture. Launch with the command in AGENTS.md, press 2 for Drafts, Enter for detail, Escape then m for Move, Escape then e for Edit, Escape then 4 for Stats. Captured at 150 columns and 45 rows on design/desktop. Terminal styling is stripped and the text typeset in monochrome on a dark 1440 × 900 canvas. These document layout and content only. The new concepts share a richer synthetic sample to exercise sorting and reading. Neither dataset is live. The creative references are the owner's principles, with no brand assets copied.

The sample emphasises desktop use with keyboard and pointer. The target is one local user. No mobile workflow, accounts, remote access, built-in AI or new data model is assumed. File conflicts, live refresh, all Search rules, complete keyboard parity and real builds still need production validation. Approval of a concept, detailed design and parity sign-off remain separate decisions.

Six additional comparisons cover Add, Profile, Settings, Notes, Activity and empty search. The terminal equivalents use a, 5, 6, the Notes tab, the timeline inside detail and /zznone. The terminal timeline is embedded in the preview, so the same pane appears twice. Extra desktop screenshots came from the frozen prototypes, with a fresh load before each action.
