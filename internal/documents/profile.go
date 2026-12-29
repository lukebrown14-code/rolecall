package documents

// The Profile as the gates read it: its Contact and its approved headlines.

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Profile is the Profile's text. Master is profile/master-profile.md (Contact,
// headlines, Experience, the Key Skills pool); Projects is profile/projects.md.
// Read both once per Build, so every gate sees the same text.
// Evidence supports factual claims only. It never authorizes network requests.
type Profile struct {
	Master, Projects, Evidence string
	// History, when Versioned, is every version of the two files, each file's oldest first
	// (store.ProfileLinkVersions). A link of the Profile is fetched only when a version the
	// Owner saved or imported added it, so a link a client added, or that an undo or restore
	// brought back, waits for the Owner to add it themselves (ADR-0022). A Profile that is not
	// Versioned has no client edits, and all its links are the Owner's.
	History   []store.LinkVersion
	Versioned bool
}

// Contact is the Owner's Contact, read by the store's reader.
type Contact struct {
	fields  map[string]string
	missing []string
}

// Contact reads the `## Contact` table of Master.
func (p Profile) Contact() Contact {
	values, missing := store.ContactFields(universalNewlines(p.Master))
	return Contact{fields: values, missing: missing}
}

// The Contact fields the documents print.
const (
	fieldName       = "Name"
	fieldEmail      = "Email"
	fieldLinkedIn   = "LinkedIn"
	fieldGitHub     = "GitHub"
	fieldWorkRights = "Work rights"
)

// Name is the Owner's name, "" when the Profile has none.
func (c Contact) Name() string { return c.fields[fieldName] }

// Email is the Owner's email, "" when the Profile has none.
func (c Contact) Email() string { return c.fields[fieldEmail] }

// WorkRights is the Owner's work rights line, "" when the Profile has none.
func (c Contact) WorkRights() string { return c.fields[fieldWorkRights] }

// Line is the first line of a document's header: email, phone, location, LinkedIn and
// GitHub, less the fields named in omit.
func (c Contact) Line(omit ...string) string {
	var parts []string
	for _, field := range []string{fieldEmail, "Phone", "Location", fieldLinkedIn, fieldGitHub} {
		if v := c.fields[field]; v != "" && !slices.Contains(omit, field) {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " | ")
}

// Check is the Contact gate: Name and Email, or nothing is built.
func (c Contact) Check() error {
	if len(c.missing) == 0 {
		return nil
	}
	return errors.New("\n  contact gate: profile/master-profile.md has no " +
		strings.Join(c.missing, ", ") + " in its ## Contact table.\n  Add the field(s) and build again.")
}

// --- headlines ------------------------------------------------------------------

var headlinesHeading = regexp.MustCompile(`(?m)^## Headlines[^\n]*\n`)

const (
	fallbackHeadline = "Software Engineer"
	// cvHeadlineRow is the Headlines row a CV uses.
	cvHeadlineRow = "General"
)

type headlineRow struct{ track, headline string }

func (p Profile) headlineRows() []headlineRow {
	text := universalNewlines(p.Master)
	at := headlinesHeading.FindStringIndex(text)
	if at == nil {
		return nil
	}
	body := text[at[1]:]
	if end := strings.Index(body, "\n## "); end >= 0 {
		body = body[:end]
	}
	var rows []headlineRow
	for _, line := range splitLines(body) {
		cells := splitCells(strings.TrimPrefix(strip(line), "|"))
		if len(cells) < 2 || cells[0] == "" || cells[0] == "Track" || strings.Trim(cells[0], ":- ") == "" {
			continue
		}
		rows = append(rows, headlineRow{cells[0], strip(strings.ReplaceAll(cells[1], `\|`, "|"))})
	}
	return rows
}

// splitCells splits a table row at each pipe no backslash escapes, and trims the cells.
func splitCells(row string) []string {
	var cells []string
	start := 0
	for i := range len(row) {
		if row[i] == '|' && (i == 0 || row[i-1] != '\\') {
			cells = append(cells, strip(row[start:i]))
			start = i + 1
		}
	}
	return append(cells, strip(row[start:]))
}

// Headline is the approved headline for a Track, else the Profile's first one.
func (p Profile) Headline(track string) string {
	rows := p.headlineRows()
	for _, r := range rows {
		if r.track == track {
			return r.headline
		}
	}
	if len(rows) > 0 {
		return rows[0].headline
	}
	return fallbackHeadline
}

// CVHeadline is the headline a CV is built with: override when not nil, else the
// Profile's General headline.
func (p Profile) CVHeadline(override *string) (string, error) {
	if override != nil {
		if h := strip(*override); h != "" {
			return h, nil
		}
		return "", errors.New("rolecall: the headline parameter is empty")
	}
	for _, r := range p.headlineRows() {
		if r.track == cvHeadlineRow {
			return r.headline, nil
		}
	}
	return "", errors.New("\n  headline: profile/master-profile.md has no General row in its" +
		" ## Headlines table.\n  Add `| General | <headline> |` or pass the `headline` parameter.")
}

// headlineErrors holds a headline to the approved ones. A narrowed one passes when its
// title, the part before any "|", is in the JD.
func (p Profile) headlineErrors(headline, jd string) []string {
	rows := p.headlineRows()
	if len(rows) == 0 || slices.ContainsFunc(rows, func(r headlineRow) bool { return r.headline == headline }) {
		return nil
	}
	title, _, _ := strings.Cut(headline, "|")
	if title = lower(strip(title)); title != "" && strings.Contains(lower(jd), title) {
		return nil
	}
	return []string{"headline " + repr(headline) + " is not an approved headline and its title is not in the JD"}
}
