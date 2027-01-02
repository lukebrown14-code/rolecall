# Profile, trusted links and form answers

Your **Profile** is the locked fact set for every Resume, Cover letter, CV, and interview sheet: Rolecall's build gates refuse to generate a PDF if a draft introduces titles, dates, metrics, or claims missing from your Profile.

## Required Contact and Headlines tables

Edit your Profile on the **Profile** screen (or via approved MCP Profile tools). Two sections in `profile/master-profile.md` control PDF builds:

- **`## Contact` (required):** Must hold a two-column `| Field | Value |` table with non-empty `Name` and `Email` rows (optional: `Phone`, `Location`, `LinkedIn`, `GitHub`, `Work rights`). Missing `Name` or `Email` fails every PDF build; trailing italic notes such as `*(subclass never printed)*` are stripped from output.
- **`## Headlines` (for general CVs):** `build_cv` reads the `General` row of `## Headlines` unless you pass an explicit `headline` argument.

## Structured career entries and facts

Under **Experience**, **Projects**, and **Education**, the **Profile** screen lists each job, project, or course with what you did, and a field that adds another point. **Edit job** opens its dates and details, canonical and approved variant titles, and bullet points. Each save records a version in `rolecall.sqlite` with **Undo** beside it, and refuses concurrent external edits rather than overwriting them.

Your AI client can also record verified facts from conversation (`capture_evidence`) and check unsent Leads and Drafts against your current Profile with `profile_drift`. Removing a claim from a Markdown section leaves any matching professional fact active until you remove it in Desktop or ask your client to call `retire_evidence`.

## Trust links for PDF checks

`build_documents` checks `http://` and `https://` links in your Resume and Cover letter for dead pages (`404` or `410`), but **fetches only links you trust** so a prompt-injected AI client cannot exfiltrate private data inside a URL ([ADR-0022](../../adr/0022-mcp-clients-may-edit-what-the-owner-can.md)).

- Links present in your Profile before any AI client first edited a Profile file are trusted automatically.
- Links added later by an AI client are skipped (`not checked: the Owner has not trusted it`) until you follow the notice on the **Profile** screen to **Links to check** and click **Trust this link**.

## Reusable form answers (`form-answers.yml`)

Store recurring application-form answers—legal name, address, phone formats, work rights, notice period, declarations, consents, and custom questions—in `profile/form-answers.yml` ([SCHEMA.md](../../reference/SCHEMA.md#form-answersyml)).

- Skills read validated answers through `rolecall://profile/form-answers` and ask you whenever a key is blank or absent (`unknown_policy: ask`).
- For common questions (visa expiry, criminal convictions, travel plans, current pay, privacy policy), your AI client offers one short interview you can stop at any point. For each you save an answer, choose to be asked every time, or skip. Travel plans and current pay are asked again after 30 days. Relatives at the company and declarations that your answers are true are always asked on the form.
- Change them yourself under **Profile › Reusable answers**. Each answer saves with **Undo**, and earlier sets can be restored there.
- `form-answers.yml` never enters a Resume, Cover letter, or CV.
- Updating `consents`, `declarations`, `diversity` or a common question over MCP (`set_form_answer`) requires your explicit instruction for that exact value (`confirmed: true`) and respects the **Form answers** AI guardrail.
