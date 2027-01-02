# Rolecall

Rolecall: a local, single-Owner job tracker with a Desktop app over one core, and an MCP server and a Plugin that let the Owner's AI client (their Harness) write tailored resumes and cover letters from a locked fact set.

## Language

**Owner**:
The individual job seeker whose Profile and Applications live in a Workspace. An Owner can pursue multiple career tracks using one Profile.

**Workspace**:
The Owner's private folder holding rolecall.sqlite for structured records and portable files for Documents, attachments and exports. Never part of Rolecall's code.
_Avoid_: data dir, project

**Settings**:
The Owner's local preferences (Workspace location, editor, follow-up threshold, appearance), kept in a private config file outside the Workspace. The Owner reads and changes them on the Settings screen, or by editing that file.
_Avoid_: preferences, options, config (for the Owner-facing idea)

**Editor**:
The program the Owner chooses to open an Application's files. Any program that takes a file works; if none is chosen, the Owner's environment default applies.
_Avoid_: text editor, IDE

**Track**:
A group of related target roles the Owner is pursuing (e.g. SWE, Platform). Each Application has one editable primary Track. Active Tracks feed discovery. Paused Tracks keep their roles and Applications available in the Workspace.
_Avoid_: category, stream, career path

### Front end

**Desktop app**:
Rolecall's UI and its one front end over the core (`internal/store`): a Go app that renders HTML with `html/template` and HTMX over a loopback server on 127.0.0.1 and opens in a native window (AppKit + WKWebView on macOS, GTK4 + WebKitGTK on Linux), with browser mode kept as a fallback behind `--browser`. It has no AI of its own, no keyboard shortcuts or command palette (a Help page is in the spine), no Build button and an opt-in Harness handoff (ADR-0010, ADR-0012, ADR-0013, ADR-0014, ADR-0017).
_Avoid_: dashboard, web app (for this)

**Browser mode**:
The Desktop app's screens opened in the Owner's own browser instead of its window, on the same computer.
_Avoid_: web version, self-hosted version

**Update**:
Replacing the installed Rolecall with a newer version. It changes the program, never the Owner's records. A change to an Application is an edit, not an Update.
_Avoid_: upgrade (for the button), patch

**Release notes**:
The short, plain-English account of what one version of Rolecall changes for the Owner. The app lists them in Settings, under Updates.
_Avoid_: changelog, list of pull requests

### Screens

The Desktop app's screens, as the spine down the left names them: Search, then Today, Leads, Preparing, Waiting to hear, Interviews & offers and All applications, then How it's going, Profile, Settings and Help.

**Today**:
The screen of what needs attention now: what is booked or closes, by day, with Follow-ups due, offers to answer and Leads to decide beside it. Its count is what is due today or late; Follow-ups are counted apart.

**Leads**:
The screen of Leads to decide on, with tabs for Dismissed and Filtered Applications. A Lead opens in its row, with a summary to decide on. The spine counts them.

**Preparing**:
The screen of Applications the Owner chose to make and has not sent: Shortlisted and Draft. Ready reflects current Documents on an unsent Application and is not a Status.
_Avoid_: Drafts (for the screen)

**Waiting to hear**:
The screen of Applied Applications, with the follow-ups due marked. An interview gone quiet appears here too.
_Avoid_: Submitted (for the screen)

**Interviews & offers**:
The screen of Interviewing, Offer and Accepted Applications.

**All applications**:
One table of every Application across Tracks, whatever its Status, with a Closed tab. It can be grouped by Status.
_Avoid_: Pipeline, board

**Close the search**:
What the Owner can do after accepting a job: withdraw the other sent Applications and dismiss the unsent ones, as one change with one Undo.

**Search**:
The screen that looks through every Application, open and closed: names, people, notes, interviews, gaps, places and ads. It also finds pages of Profile and Settings.

**How it's going**, **Profile**, **Settings**:
What the record shows of the whole search, in sentences; the Owner's fact set; and the Owner's preferences.
_Avoid_: Stats, dashboard (for How it's going)

**Compare**:
The page that puts Applications at Interviewing and Offer side by side, opened from Interviews & offers or from an offer.

### Status groups

**Closed**:
Rejected plus Withdrawn: a sent Application that ended. The Closed tab of All applications and How it's going count the same two Statuses. Dismissed is never Closed.
_Avoid_: ended, over (for these)

**Active**:
Every readable Application that is not Closed, Dismissed or Filtered. The readiness share counts active Applications only.

**Ever reached / currently at**:
How a count reads a Status. How it's going counts the Applications that ever reached a Status ("Ever reached"); a tab or view counts the Applications at it now. So the first is never below the second.

### Profile

**Profile**:
The locked fact set every document is written from: career facts plus the rules for using them. Nothing goes in a document that is not in the Profile.
_Avoid_: personal details, master profile (for the whole set)

**Contact**:
The Owner's name and how to reach them, printed on every document: Name and Email are required; Phone, Location, LinkedIn, GitHub and Work rights are optional. Part of the Profile. Only ever the Owner's: someone the Owner writes to about an Application is a Person.
_Avoid_: personal details, identity

**Trusted link**:
A Profile link the Owner trusts, so a Document build may fetch it to check it. The links in the Profile before a client first edited it are trusted; any other link waits until the Owner chooses **Trust this link** in the Desktop app. After the first trust, no save and no client grants trust (ADR 0022).
_Avoid_: saved link, approved link

**Experience**:
One employment entry in the Profile: employer, dates, approved titles, bullets.
_Avoid_: job, role (for these)

### Sweeping

**Platform**:
A board vendor with a public API or scrapeable structure the Sweep knows how to read (e.g. Greenhouse, Ashby). Each Platform has its own collector.
_Avoid_: board type, provider

**Source**:
One place the Owner looks for roles, as an entry in the Source registry: an api Source the Sweep fetches (a Platform and its target boards, e.g. greenhouse with cultureamp), or a browser or manual Source (LinkedIn, Jora) the Harness searches by hand. Each has an access status (works, 403, login wall, cloudflare) and may carry its own Search rules.
_Avoid_: board (alone), feed

**Source kind**:
What a Source lists, independent of how it is searched. A Company board lists
roles at one employer. A Job board lists roles from multiple employers, as a
recruiter or aggregator does. Sources without an Owner choice or Platform
default show as Not set in Settings → Job boards.

**Search rule**:
A Workspace setting that rules a role out without judgement: a posting-age limit, an applicant cap per Source, a contract-length preference, or a title pattern to exclude. Applied by the Sweep, by the Lead writer and by a rules check over saved Applications. Writing style is not a Search rule.
_Avoid_: filter (for the setting), preference

**Sweep**:
A mechanical run of all Sources: fetch, filter by Track and Search area, dedupe. Judges nothing; its output is candidates the Harness triages into Leads.
_Avoid_: search, scan

**Search area**:
The places a role must be in, and whether remote roles count, for a Sweep to keep it. Not the Owner's own location, which is part of their Contact.
_Avoid_: location (alone), region

**Source label**:
How far a Source's search results can be trusted, shown on every Source. **Checked by Rolecall**: an api Source whose boards the last Sweep read in full. **Unconfirmed**: any other Source the Owner has not confirmed, an api one that was never read in full, or whose last read failed or fell short, included. **Confirmed by you**: a Confirmation in force. **Check again**: a Confirmation over 30 days old, or whose Source has changed since, until Rolecall has read a new api one in full.
_Avoid_: verified, trusted (for a Source)

**Confirmation**:
The Owner's word, given on Settings → Job boards, that a recorded search by hand matched what the site showed. Only the Owner gives or takes one back; no Guardrail lets a client do it.
_Avoid_: approval, verification

**Jobs found**:
How many roles passed the Owner's rules at a Source's last successful search, saved already or not. Never the total the site showed.
_Avoid_: results (for this)

### Applying

**Application**:
A role saved with its own job folder, from the moment it is added, whatever its Status.
_Avoid_: job, draft (as a noun for the whole thing)

**Status**:
The single value saying where an Application is: Lead, Shortlisted, Draft, Applied, Interviewing, Offer, Accepted, Rejected, Withdrawn, Dismissed. The Owner sets it. Building Documents advances a Lead or Shortlisted Application to Draft. The latest entry in the append-only SQLite history determines Status (ADR-0016).
_Avoid_: stage, lane, section (for these)

**Recorded by mistake**:
A Status the Owner put back because it never happened. The history keeps it and says so; counts and dates leave it out.
_Avoid_: undone (that is a move taken back with Undo)

**Offered pay**:
The pay an employer offered the Owner, apart from the pay the ad states and the salary the Owner asked for.
_Avoid_: salary (for this)

**Lead**:
The Status of an Application saved as worth a look that the Owner has not committed to. From a Sweep or added by hand.
_Avoid_: shortlist row, candidate (once saved)

**Draft**:
The Status of an Application the Owner has committed to but not yet sent.

**Rejected**:
The Status of a sent Application the employer turned down.
_Avoid_: dismissed (for this)

**Skipped ads**:
Ads the AI client skipped or excluded before saving an Application. Each Track lists them with reasons. The Owner can save an identified ad as a Lead that Search rules leave alone.

**Dismissed**:
The Status of an unsent Application the Owner chose not to pursue. Kept and restorable, and skipped by future Sweeps.
_Avoid_: rejected, deleted, passed (for this)

**Filtered**:
A Dismissed Application a Search rule removed, with the reason (expired, blocker, applicant_cap…) recorded beside it. Listed apart from the ones the Owner dismissed, and restorable; once restored no rule dismisses it again.
_Avoid_: expired (as a Status), discarded

**Recruiter**:
The agency that posted an ad for a client. The client is the Application's company, the real employer, and is what Fit, duplicate checks and Search rules use.
_Avoid_: agency (as a field), employer (for the recruiter)

**Person**:
Someone the Owner writes to about one Application, such as a recruiter, the hiring manager or a referrer: a name, their role, and an email or link. The Desktop app lists them as People, and its Edit form edits every Person. Never the Owner's Contact.
_Avoid_: contact (for these)

**Likely duplicate**:
A saved Application that is probably the same role as a new one: the same employer and normalised title, or the same ad text. Refused unless the Owner says it is a different role.
_Avoid_: dupe

**Deadlines**:
The view of every Lead and Draft with a deadline still to come, soonest first: a closing date, or a Lead whose ad is within the expiry warning of the max posting age. Those whose closing date has passed follow, then the ones whose date was unclear.
_Avoid_: due list

**Gap**:
Something an ad asks for that the Profile does not cover, as a Fit write-up names it. How it's going counts them across every Application.
_Avoid_: Insights, weakness

**Follow-up due**:
A sent Application (Applied or Interviewing) that has gone the follow-up period (`follow_up_days`, due on the day it ends) without a Status change or a recorded follow-up; a move undone within 15 minutes is no change. It is a reminder, not a Status. It clears when the Status changes or when the Owner records that they followed up, and comes back once the follow-up period passes again. A next step booked for today or later holds it until that day has passed.
_Avoid_: stale, reminder

**Next step**:
What the Owner does next on an Application and when (`next_step`: a date, optionally a time, and a few words). Shown on Applied, Interviewing and Offer rows and in the detail. Not the card's `NEXT` row, which suggests the key to press.

**Close reason**:
Why a Rejected or Withdrawn Application ended (`close_reason`), asked when it moves there and optional, and changed later from Edit. How it's going counts Applications by it.

**Response**:
A sent Application that reached Interviewing or Offer. A rejection without an interview is not a Response. An Application at Interviewing, Offer, Rejected or Withdrawn was sent, whether or not its Applied was recorded. Response rate leaves out Applications sent within the follow-up period, because they are too new to judge. A move the Owner undid never happened.
_Avoid_: reply, callback

**Fit**:
How well an Application matches the Profile, rated High, Medium or Low using evidence, transferable skills, gaps and uncertainty. An Application without an assessment is Unassessed. Legacy verdicts map Strong to High, Good to Medium, and Marginal and Poor to Low. The original verdict and reasoning are retained.

_Avoid_: score, match

**Interest**:
How much the Owner wants a role, rated independently of Fit. Interest is High, Medium, Low or Unassessed. An Owner rating takes precedence over the prediction. Clearing the Owner rating returns to the saved prediction.

**Resume**:
The resume tailored for one Application, written from the Profile. It is one of the Application's two Documents, beside the Cover letter.
The Owner's general, untailored resume is a CV, not a Resume.

**Cover letter**:
The letter tailored for one Application, written from the Profile: its second Document, not needed when the Application is Resume only.
_Avoid_: letter, cover (for these)

**CV**:
A resume written from the Profile for no Application: the Owner's everyday one (`cv/general.md`) or another kept in `cv/`, such as a long master version. It is built by `build_cv` (the Desktop app has no Build), has no Status and is never one of an Application's documents.
_Avoid_: general resume, master resume (as names for the file)

**Document**:
The Resume or the Cover letter of one Application, always called by that name. Each is Written, then Built: the Resume and, unless the Application is Resume only, the Cover letter, so four steps or two. Document progress counts that one set ("○ 2/4 ready"). Its file name (resume.md) shows only where it is opened, muted.
_Avoid_: letter, cover, present, absent, empty (as a Document's state) (for these)

**Input**:
A file a Document is written from that is never counted as one: the JD (`jd.md`, the ad's text) and Gaps (`gaps.md`, what the Profile lacks for the role). Each has its own tab and is ready (it has text) or missing; the Docs tab lists them under Inputs, not counted.
_Avoid_: document (for these)

**Written**:
A Document's first step: its file has text. It does not mean a PDF exists; an empty file is not written.
_Avoid_: done

**Built**:
A Document's second step: its PDF is in `out/`, drawn as "✓ PDF" beside the Document's name ("✓ Resume ○ PDF"). A PDF older than its Document is out of date ("⚠ PDF") and is not Built until built again (SCHEMA.md). Every needed Document Built is Ready.

**Form record**:
What the AI client entered in an employer's form for one Application: the answers, blanks, consents and files. The Owner reviews it before approving the submission.
_Avoid_: form answers (for this)

**Attached file**:
A file the Owner picks in the Desktop app to send as an Application's Resume or Cover letter, or as their general CV: a copy kept in the Workspace, at most one for each. A current PDF in a Document slot counts toward Ready. Attach, replace and remove change only the copy.
_Avoid_: upload (for the kept file), attachment (in code and docs)

**Coverage**:
How many of the Documents an Application needs have a file to send, "1 of 2": an Attached file or, if there is none, the built PDF. The Desktop app's meter. Coverage includes non-PDF files.
_Avoid_: ready, readiness (for this)

**Template**:
The design every document is built with. The Plugin ships a default; a Workspace can override it with its own.
_Avoid_: brand, theme

**Build**:
The step that turns an Application's documents into PDFs, run by `build_documents` (and `build_cv` for a CV). The verb is "build", and "Built N PDFs" reports one. It is not a synonym for Written, which is about the text alone; a build of a Lead appends Draft.
_Avoid_: compile, render

**Ready**:
The Resume has a current built or attached PDF. The Cover letter also needs one unless its requirement is omitted (ADR-0004 and ADR-0017). The list says "✓ ready"; until then it counts the Document steps done, "○ 2/4 ready".
_Avoid_: Stage (retired: Prepared, Assessed, Written, Ready as one pipeline)

**Resume only**:
An Application sent without a cover letter, by choice. It is Ready with the resume PDF alone. The stored Cover letter requirement is omitted.

### Agent work

**Bring your own agent (BYOA)**:
The design in which Rolecall has no AI of its own. The Owner's Harness does all AI work and meets Rolecall through the MCP server's typed tools and resources. The Owner saves approved Profile changes in the Desktop app or their Editor, or asks the Harness to save them through MCP (ADR 0022). MCP is the Workspace contract (ADR 0011). The optional Handoff passes task and status metadata.
_Avoid_: built-in AI, AI integration

**Harness**:
The AI coding tool the Owner already uses (Claude Code, Codex, Gemini CLI, opencode…). It does all AI work using the Owner's own credentials and model. First-run copy explains it in those words: "connect a Harness, the AI coding tool you already use".
_Avoid_: provider (for the harness), AI connection

**MCP server**:
`rolecall mcp`, a stdio server over the core that the Harness or any MCP client connects to and does its work through typed tools: capture a Lead, read the Profile, set a Fit, write a Document, run a Sweep, build PDFs. It is the only way an AI client calls Rolecall (ADR 0013), replacing the Workspace's files as the contract, and it enforces the Agent row of SCHEMA.md's "Who may change what". The tool contract lives in `docs/reference/mcp.md` (ADR 0011).
_Avoid_: API, plugin host (for this)

**Guardrail**:
The Owner's choice, for one kind of change in one Workspace, of what happens when a Harness tries to make it: Block, Ask each time or Allow. Together they are the AI guardrails. Protections the Owner cannot relax are not Guardrails.
_Avoid_: permission, safety setting, toggle (for this)

**Handoff**:
The Owner sends a supported task and the selected Application's ID from Desktop to a compatible Harness. The Harness does the work through MCP and handles decisions in its own interface. Desktop shows when the Harness needs the Owner's attention and links to the Application.
_Avoid_: AI action, job (for this)

**Plugin**:
The Rolecall skill and Templates. The skill routes the Owner’s request to focused guides and uses typed MCP to work with the Workspace.
_Avoid_: extension, integration
