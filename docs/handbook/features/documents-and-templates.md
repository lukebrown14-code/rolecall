# Documents, templates and submissions

Each Application tracks up to two **Documents**—its tailored **Resume** and, unless omitted, its **Cover letter**—from Markdown draft (`Written`) to verified PDF (`Ready`) and frozen submission packet (`sent/`).

## Written, Ready and attached PDFs

Rolecall derives Document readiness on each read rather than storing a flag ([SCHEMA.md](../../reference/SCHEMA.md#documents-state)):

| State | Rule |
| --- | --- |
| **Ready** | A current Resume PDF and, unless Cover letter requirement is `omitted`, a current Cover letter PDF |
| **Written** | Not Ready, and `resume.md` contains non-whitespace text |

A current PDF comes either from `build_documents` (`out/*.pdf`) or from a valid PDF you attach manually on the Application's **Resume** or **Cover letter** slot (`attached/<document>/`, up to 20 MB; `.docx`, `.odt`, `.rtf`, `.txt`, and `.md` attachments count toward Coverage, whereas only a current valid PDF satisfies **Ready**). Editing `resume.md` or `cover-letter.md` immediately marks older PDFs out of date (`⚠ PDF`) until rebuilt or re-attached. Building PDFs on a `Lead` or `Shortlisted` Application advances its Status to `Draft`.

## General CVs

A **CV** is an untailored resume for no specific Application, stored as `cv/general.md` (or `cv/<name>.md`). Ask your AI client to draft (`write_cv`) and build (`build_cv`) it into `cv/out/<name>/`, or attach your own file in `cv/attached/` from **Profile**, where you download the finished PDF.

## Make your documents yours

To increase body text size by 1 pt without editing Typst files, select the `large_text` preset via `set_template_preset` (or reset to `default`), and set your Resume page target (1–10, default 2) plus Cover letter word and Key Skills limits under **More › Settings › Documents**.

To customise layout, colours, or typography for one Workspace, copy `brand.typ`, `resume.typ`, or `cover-letter.typ` from `plugin/templates/` into `<workspace>/templates/` and edit your copy (leave `templatePreset` unset so overrides apply). Keep the `{{NAME}}`, `{{CONTACT}}`, and `{{BODY}}` markers intact; `rolecall doctor` lists active overrides, which do not receive bundled Plugin updates ([SCHEMA.md](../../reference/SCHEMA.md#templates-optional-document-template-overrides)).

## Frozen `sent/` packets and browser submissions

Moving an Application to **Applied** requires **Ready** PDFs (unless you explicitly confirm forcing the move) and freezes an immutable snapshot into `sent/` containing your drafts, built PDFs, attached files, and `sent/manifest.yml` (timestamp, URL, Source, employer `application_id`, and stated salary). Undoing an accidental move to `Applied` renames `sent/` aside to `sent.undone-<YYYY-MM-DD>/` so the next real submission freezes a fresh packet.

If you move an Application to **Applied** again and `sent/` holds other documents, Rolecall renames it to `sent.earlier-<YYYY-MM-DD>/`, freezes a new packet and tells you. Undo puts the earlier packet back. If the same documents are there, the packet stays. If Rolecall stops part way, the next start repairs what the recorded file digests prove and leaves anything else for you to check. It never deletes a packet.

When your AI client assists with a live employer form (`browser_submission`), Rolecall stages your current PDFs in `.submission-<attempt>/` and never clicks **Submit** itself—your Harness pauses for explicit final approval on that one Application (`approve` → `submit_once`). While an approved attempt awaits confirmation (`verify`), conflicting Status moves are locked until you confirm receipt (`confirm`, which renames the staged PDFs to `sent/` and logs `Applied`) or abort (`not_received`).

Your AI client keeps a **form record** of each form it fills: the address, every question and answer, blanks and why, consents ticked or not, and the files attached. Sensitive answers (visa, health, convictions) are recorded only as answered, unless you chose to save them. It can fill several forms in one request, then list which are ready for approval and which need your answers. You still approve and submit one Application at a time, and a changed answer or file needs a new approval. The record is kept in `sent/form-record.md`, backups and the portable export.

If you finish a prepared form and submit it yourself, tell your AI client which files the employer received. It records that in one step (`owner_submitted`), saves only those files in `sent/` and logs `Applied`.
