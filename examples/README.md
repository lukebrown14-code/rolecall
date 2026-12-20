# Showcase Workspace

`examples/workspace` is a complete, fictional Workspace for trying Rolecall and reproducing bugs.
Everyone and every company in it is made up, and every email address is at `example.test`.

```sh
demo=$(mktemp -d) && cp -R examples/workspace/. "$demo/" && go run ./cmd/rolecall --dir "$demo"
```

The command makes a temporary copy so migration and edits leave the checked-in files intact.
The legacy reader tests add `examples/malformed-application` separately to exercise error reporting.

## What is in it

- **Owner:** Casey Marlow, a Melbourne software engineer. `profile/` holds a full Profile
  (Contact, Headlines, Experience, Key Skills, Facts that are NOT available) and the three other
  Profile files. `cv/general.md` is built to PDF, and `cv/attached/` holds a CV file the Owner
  attached.
- **Applications**, in `jobs/SWE` and `jobs/Platform`:

| Status | Application | Shows |
| --- | --- | --- |
| Lead | Kestrel Freight, Backend Engineer (Go) | Fit Good, `fit.md` with gaps, pay, close date |
| Lead | Lyrebird Media, Senior Platform Engineer | contract via a recruiter, day rate, Fit Marginal |
| Lead | Saltbush Labs, Software Engineer, Data Tools | ad summary only, not assessed |
| Draft | Corella Pay, Software Engineer, Payments Platform | Ready: resume and letter built |
| Draft | Bluegum Health, Full Stack Engineer | Written: resume written, letter not, no PDFs; a cover letter file attached |
| Applied | Paperbark Software, Backend Engineer | Follow-up due, a contact |
| Applied | Mallee Robotics, Software Engineer, Fleet Tools | Resume only |
| Interviewing | Tidewater Analytics, Platform Engineer | next step, contacts, notes |
| Offer | Ironbark Energy, Software Engineer, Grid Systems | next step |
| Rejected | Wattlebird Games, Backend Developer | close reason `after-screen` |
| Withdrawn | Quandong Travel, Platform Engineer | close reason `salary` |
| Dismissed | Numbat Security, SOC Analyst | Fit Poor, dismissed by the Owner |
| Dismissed | Glasswing Insurance, Senior Backend Engineer | Filtered by the citizenship blocker |

Every Application that was sent has its PDFs in `out/` and a frozen `sent/`. Dates are fixed
around November 2026, so relative labels ("applied 3w ago", Follow-up due, posting age) drift
as time passes.

Three tests keep it honest, all on a temporary copy:

| Test | Fails when |
| --- | --- |
| `TestShowcaseWorkspace` (`internal/store/tests`) | a Status goes missing, a sent Application loses its PDFs, or the malformed example is fixed by accident |
| `TestShowcasePythonReaderAgrees` (`internal/store/tests`) | the Plugin's `meta.py` reads an Application differently from the Go store |
| `internal/documents/tests/showcase_test.go` | a gate would now refuse one of its resumes, letters or its CV, so the checked-in PDFs no longer match a rebuild |

## Rebuild the PDFs

After changing a `resume.md`, `cover-letter.md` or the Profile, make a fresh temporary copy
as above. Connect a Harness to `rolecall mcp --dir "$demo"` and rebuild with `build_documents`
or `build_cv` (the build needs pandoc, typst and poppler).

Copy the rebuilt PDFs back to the checked-in `out/` folders. For a sent Application, also copy
the new PDFs into `sent/out/`. A build can advance a Lead to Draft in the temporary database.
