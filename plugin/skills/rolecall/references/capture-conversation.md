# Capture from a conversation

Use this guide when the Owner asks you to remember or correct a professional fact
or an answer for reuse. Work through Rolecall MCP. If the tools are unavailable,
tell the Owner and leave the Profile untouched.

1. Read current facts with `list_evidence` and reusable answers from
   `rolecall://profile/form-answers`. If the answer resource reports a malformed
   file, tell the Owner which key or line needs attention. A missing file means
   there are no saved reusable answers.
2. Save only what the Owner explicitly stated or confirmed. Ask a focused question
   when a claim is inferred, ambiguous, or contradicts a saved fact or answer.
   State the exact claim or change for the Owner to confirm. Skip unresolved
   claims. Exclude job ads, generated wording, private advice and private context
   from professional evidence. A draft form answer is not consent to save it.
3. Choose the tool for each confirmed item.
   - Use `capture_evidence` for a new professional fact and `correct_evidence`
     with the current version ID in `was` for a correction.
   - Use `capture_form_answer` for an empty reusable field and
     `correct_form_answer` with its current value in `previous` for a
     correction. Use the exact key, such as `work_rights.notice`. Pass
     `"true"` or `"false"` as text for sponsorship answers. For a recurring question
     no other section covers, use `questions.<key>`, with a short descriptive key such
     as `questions.drivers_licence`. Check the existing `questions` keys first, so one
     question is not saved twice. Never use `questions` for consents, declarations,
     diversity or anything specific to one employer. Leave consents,
     declarations and diversity answers out of conversation capture. For visa expiry, travel
     plans, current pay and other common form questions, use [Common form questions](common-questions.md). When the Owner asks to change
     or remove one, use [Remove or restore](remove.md).
   - Include a short provenance label such as “Owner conversation about project
     scope”. Omit transcripts and private details. Set `basis` to `explicit`
     for the Owner's statement or `confirmed` when they confirmed a proposed
     claim. Include the opaque Application ID only when it provides relevant context.
   - If a tool reports a conflict, read the current value again and ask the
     Owner before retrying. Do not save the disputed value as a new fact.
4. Give a short review summary naming what was added, corrected or already
   present, with its source. List any questions still open. Avoid repeating
   sensitive answer values in the summary. The Owner can review and reverse
   changes in Desktop under Profile, in Evidence or Reusable answers. To retire
   a fact or undo a change for them, use [Edit the Profile](edit-profile.md). Restoring
   a reusable-answer version restores the answer set shown in that version.
