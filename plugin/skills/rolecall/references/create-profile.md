# Create Profile

Build the Owner's Profile: the fact set every Application document must come from. The Owner
approves the finished Profile before it is treated as their locked fact set. All reading,
drafting and questions happen in the Owner's Harness; Rolecall does not send Profile data to a
service.

Read `rolecall://profile` first and use existing facts as the starting point. The Profile
is Owner-managed. Draft proposed text for review and show the Owner where to save it in
More › Profile. Keep their original CV outside the Workspace while reading it.

## 1. Choose how to start

Ask which route the Owner wants if they have not said. They can switch routes at any time.

### From a resume or LinkedIn export

Read the source CV or export the Owner provides outside the Workspace. If they point to a
saved Markdown CV, use `read_cv` with its name. Extract every Experience, including the
employer, dates, approved titles, work and results, and draft the other facts it supports.
Keep responsibilities distinct from results and ask about gaps.

Show the draft and ask focused questions for missing, unclear or conflicting facts. Resolve
dates and titles with the Owner, and ask for concrete outcomes where the source only describes
responsibilities. Do not treat a LinkedIn export or a resume as authoritative when its facts
conflict; ask the Owner which is correct.

### From scratch

Ask about each Experience in turn. For every entry, collect the employer, dates, approved
title(s), what the Owner did and the results. Confirm each entry before moving on. Then ask about
skills and education, and ask whether there are projects or other career facts they want in the
Profile. Ask one clear question at a time and record only facts the Owner confirms.

## 2. Fill the Profile

Draft text for the main Profile with a `## Contact` section and the career facts. The Contact
section must be a two-column table in the exact shape read by the Contact reader:

```markdown
## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |
| Phone | +61 400 000 000 |
| Location | Brisbane, QLD |
| LinkedIn | linkedin.com/in/alexquinn |
| GitHub | github.com/alexquinn |
| Work rights | Full working rights in Australia |
```

`Name` and `Email` are required. Include other known Contact fields and omit unknown ones; never
invent values. Use the field names and Contact table rules in `SCHEMA.md` so both the Go Profile
reader and Plugin Contact reader can read it. Keep headings as `## Contact` and other top-level
Profile sections as `## ` headings.

For every Experience, record the employer, dates, approved title(s) and evidence-based bullets
for the work and results. Keep skills, education, projects and other confirmed facts under clear
headings. Draft Projects for project facts when useful, and draft a Phrasing bank only from wording the Owner supplied or approved. Draft writing preferences from what the Owner states.

Keep gaps and unresolved questions visible during drafting. Do not add estimates, inferred
metrics, unapproved titles, or facts merely because they would make the Profile look complete.

## 3. Review and approve

Show the Owner the complete proposed Profile, including Contact and every Experience, and list
any unanswered questions or conflicts. Ask the Owner to review the facts and approve the Profile.
Revise it until the Owner approves. If required Contact fields are missing, explain that the
build needs Name and Email and ask for them; do not fabricate them or claim the Profile is
complete.

After review, ask the Owner to save the approved sections in the Desktop Profile editor.
Once they confirm the save, reread `rolecall://profile` and call `profile_drift` to report
any affected drafts. Leave the drafts for a separate request.

## 4. Offer the form answers

Application forms ask the same questions every time. Offer to record the answers once in
`profile/form-answers.yml` (the shape and keys are in `SCHEMA.md`); skip it if the Owner
declines.

- Ask for the sections one at a time: `identity` (title and legal name), `address`, `phone`,
  `links`, `work_rights`, `declarations`, `consents`, then `flexible_work`. Say that
  declarations and diversity answers are sensitive and that any question can be skipped.
- Record only what the Owner says. Leave out what they skip: never write a placeholder, and
  never infer gender, a diversity answer or a declaration from anything else.
- Prepare the approved values with `unknown_policy: ask`. The Owner saves them via their
  Editor using the form-answer contract in SCHEMA.md.
- After they save, read `rolecall://profile/form-answers` to verify the values. Report any
  malformed fields or unknown keys so the Owner can correct them.

The Owner can attach their original CV from the Desktop Profile screen.
