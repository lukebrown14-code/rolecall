# Independent review · quick · desktop only

Review C1 and C2 in the same order with the same evidence and the design-review rubric. Read variations/BRIEF.md, BRIEF.md and BASELINE.md in design/explorations/desktop. Use only each concept's source and unannotated screenshots plus your own local tests. No rationales or other assessments. Start each journey afresh. Inspect workspace.png, compact.png, detail.png, edit.png, move.png, stats.png dark.png and signature.png. Try the file URLs in Chromium with Node Playwright at 1280 × 800 and inspect the 1440 × 900 renders too. No production integration is expected. Separate simulation limits from observed design problems. Score half steps 1–10 UI and UX independently or both null with reason.

| ID | Item | Evidence and check |
| --- | --- | --- |
| E1 | Navigation and controls | workspace, compact and dark. Identify location, primary action, focus and selected states. |
| E2 | Records and filters | workspace and compact. Scan company, title, Fit, timing and readiness. |
| E3 | Reading and activity | detail. Locate JD, evidence, Notes and history. |
| E4 | Form and feedback | edit. Inspect hierarchy, focus, labels and recovery. |
| E5 | Status choice | move. Assess status order, caution and cancellation. |
| E6 | Reporting | stats. Distinguish current counts, past transitions and response denominator. |
| E7 | Signature interaction | signature.png. Try its distinctive control. Assess delight, discoverability, usefulness and cost. |
| J1 | Find and recover | Search for Northline, try zznone and clear. Can you return to Northline? |
| J2 | Move safely | Northline → Move → Applied. Look for the incomplete-documents warning. Cancel without a move. |
| J3 | Edit safely | Open Northline Edit, change the title, cancel, verify original. |
| J4 | Read and return | Inspect Northline details, find the on-call note and return to the list. |

For every row supply a compact record with the tested path/outcome and evidence, strength, issue, specific suggested change and acceptance check. Use evidence filename or control path. Include verification status, severity, confidence and recommendation kind. State any deviations. Record actual tool results only. Reviewers must work independently. No edits to designs or combined report.

## Reviewer output

Write only your isolated scratch JSON /tmp/rc2-R1.json (replace R1 with your assigned ID). Use a flat array of 22 arrays. Each row is
`["C1E1",8,7.5,"workspace.png · path, strength and observed friction/outcome","Specific change and how to verify","medium","high","verified","improvement","S"]`
with concept C1/C2 prefixed to E1–7 or J1–4, UI, UX, observation, action, severity, confidence, evidence class, kind, effort S/M/L. Evidence class verified, observed, inferred or subjective. Kind fix, improvement or polish. Scores null if unavailable with reason. Concise language. Refer to the tested names and symptoms. No other reviewers' files or context. Do not author the main report.
