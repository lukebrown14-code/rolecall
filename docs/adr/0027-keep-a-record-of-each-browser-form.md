---
status: accepted
---
# Keep a record of each browser form

## Context

A client that fills an employer's form left what it entered only in the conversation. The Owner
could not review several forms together or look back at the answers before an interview.

## Decision

Workspace version 5 adds three tables that hold one form record for each Application: the
address, questions, consents and attached files. Its upgrade step only creates them.

- **A client saves the whole record** at the revision it read. It is everyday work with no
  Guardrail (ADR-0024), because it changes nothing the Owner wrote and submits nothing.
- **An approval names the revision** the Owner reviewed. Any change makes a new one, so
  `browser_submission` refuses the earlier approval. Once approved, the record is fixed.
- **State is worked out on each read**, and `ready_for_approval` runs the checks `approve` runs.
- **Sensitive answers are not saved** unless the Owner chose to save them in
  `form-answers.yml`. `FormAnswers.MayKeep` decides, and the answer must be the saved one.
  A question counts as sensitive unless the client marks it as safe, and Rolecall overrules
  that mark for the plainest questions by their text.
- **`sent/` gets a copy as text**, written by the step that freezes the PDFs. Backups and the
  portable export carry the record.

The number 0026 is taken by an ADR on the `v1` branch.

## Considered options

- **A file in the Application folder.** Readable without Rolecall, but it could not share a
  revision with the approval.
- **Saving only answers Rolecall knows are safe.** It cannot recognise a safe free-text answer,
  such as why the Owner wants the job, so the record would hold almost none of them.
- **A digest of an answer that is not saved**, to see whether it changed. A short answer can be
  guessed from its digest. Rolecall takes such an answer as changed each time it is sent.

## Consequences

- `approve` needs a form record. A client using an older guide is told to save one.
- Rolecall cannot see the page. A client can still leave a question out, or mark a sensitive one
  as safe in words Rolecall does not catch.
- Marking by text errs towards not saving, so an ordinary answer may be recorded only as answered.
- Upgrading is one-way (ADR-0018), and a backup is saved first (ADR-0021).
