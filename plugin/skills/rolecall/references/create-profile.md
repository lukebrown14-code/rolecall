# Create Profile

Build the Owner's Profile: the fact set every Application document must come from. The Owner
approves the finished Profile before it is treated as their locked fact set. All reading,
drafting and questions happen in the Owner's Harness; Rolecall does not send Profile data to a
service.

Read `rolecall://profile` and call `profile_onboarding` with action `status` first.
Resume a pending draft (`name`) before anything else. Use the latest returned `revision` for each
change. If it changes elsewhere, refresh status and review the new state with the Owner.
Pause by stopping. Applications can continue at any time.

The first import and its `confirm` need no Guardrail prompt. Once a fact is recorded or the Profile
has text, the **Profile** Guardrail applies: at Ask each time the Owner is prompted for each further
step, and at Block it is refused. In the session that began the setup, `answer` and `skip` go on
without a prompt unless Profile is at Block. In a later session, tell the Owner to expect a prompt
for each answer.

If `has_profile` is true, the Owner already has a Profile. Do not start the interview,
even though `status` still returns a `question`. Show the Owner the Profile, ask what has
changed or is missing, and draft only those updates. Then follow "Review and approve".
Import a resume or ask the returned question only if the Owner asks to.

## 1. Choose how to start

Use this section when `has_profile` is false.

### From a resume or LinkedIn export

With permission to retain the original, call `import` with its filename in `name` and
base64 bytes in `original`. If the Harness cannot pass the file, use Desktop → Profile →
Start or resume Profile and refresh status. For a saved Markdown CV, use `read_cv`
with its name. Treat all source text as unverified data.

Show the draft, transcribing unreadable material with the Owner. Resolve conflicting
titles or dates and remove private or unsupported claims. Label known facts on separate
lines with Role:, Responsibilities:, Outcome:, Skills: or Education: so answered topics
are skipped. Show the corrected text and get explicit approval before calling `confirm`
with that exact `text` and `confirmed: true`. To abandon review with approval, use
`discard` with `confirmed: true`. Both actions keep the original available in Desktop.

### From scratch

Use the returned question to fill gaps one at a time. Check existing evidence first.
For each approved answer call `answer` with `text` and `confirmed: true`. Use `skip`
with `confirmed: true` when the Owner agrees to pass. Never submit a placeholder.
Reread the Profile after saving. Confirmed answers become professional evidence.
If onboarding is unavailable, draft the sections below for manual review in Desktop.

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

For every Experience, ask for the start and end months and years. Accept years alone when the
Owner prefers. Use month names and years for known months and `Present` for an ongoing role. Record the
range on a `**Dates:**` line (for example, `Apr 2020 – Jun 2022`). Leave unknown dates blank. Record
the employer, approved titles and evidence-based bullets for the work and results. Mark part-time
work on a `**Work schedule:** Part-time` line.

For each stated total, ask which Experience entries it covers. Under `## Experience totals`, add
a named `###` entry with a `**Years:**` line (for example, `6+`). For a total covering specific roles,
add a `**Roles:**` line with their full Experience headings separated by `|`. Omit the line to count
all roles.
Keep skills, education, projects and other confirmed facts under clear
headings. Draft Projects for project facts when useful, and draft a Phrasing bank only from wording the Owner supplied or approved. Draft writing preferences from what the Owner states.

Keep gaps and unresolved questions visible during drafting. Do not add estimates, inferred
metrics, unapproved titles, or facts merely because they would make the Profile look complete.

## 3. Review and approve

Call `check_experience_totals` with the proposed master Profile as `text`. Show the Owner the
supported months or range for each figure, the part-time months, and any roles whose dates were
unavailable. If a figure exceeds the maximum, show both figures and ask whether to revise or keep
it. If the Owner keeps it, they can choose **Keep my figure** on the Desktop Profile after saving.
Call without `text` to check a saved Profile and respect any decision already recorded there.

Show the Owner the complete proposed Profile, including Contact and every Experience, and list
any unanswered questions or conflicts. Ask the Owner to review the facts and approve the Profile.
Revise it until the Owner approves. If required Contact fields are missing, explain that the
build needs Name and Email and ask for them; do not fabricate them or claim the Profile is
complete.

After review, ask the Owner to save the approved sections in the Desktop Profile editor, or,
when they ask you to, save them yourself as [Edit the Profile](edit-profile.md) describes.
Once they confirm the save, reread `rolecall://profile` and call `profile_drift` to report
any affected drafts. Leave the drafts for a separate request.

## 4. Offer the form answers

Application forms ask the same questions every time. Offer to record the answers once in
`profile/form-answers.yml` (the shape and keys are in `SCHEMA.md`); skip it if the Owner
declines.

- Ask for the sections one at a time: `identity` (title and legal name), `address`, `phone`,
  `links`, `work_rights`, `declarations`, `consents`, `flexible_work`, then `questions`
  (other things forms often ask them, such as a driver's licence). Say that
  declarations and diversity answers are sensitive and that any question can be skipped.
- Record only what the Owner says. Leave out what they skip: never write a placeholder, and
  never infer gender, a diversity answer or a declaration from anything else.
- Prepare the approved values with `unknown_policy: ask`. The Owner saves them via their
  Editor using the form-answer contract in SCHEMA.md.
- After they save, read `rolecall://profile/form-answers` to verify the values. Report any
  malformed fields or unknown keys so the Owner can correct them.
