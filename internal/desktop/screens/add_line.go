package screens

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The one line at the top of the Add dialog: a role as someone would say it, a link to its
// ad, or both. It is read into the boxes below, which the Owner checks before saving.

const (
	addLinePath = "/leads/add/line"
	addLine     = "line"
)

// addRead is what the line says. Said is drawn under it; static/add-lead.js puts the rest in
// the boxes that the Owner has not typed in.
type addRead struct{ URL, Title, Company, Closes, Said string }

var (
	lineLink   = regexp.MustCompile(`https?://\S+`)
	lineCloses = regexp.MustCompile(`(?i)^clos(?:es|ing)(?: on)? (.+)$`)
	lineRoleAt = regexp.MustCompile(`(?i)^(.+?) (?:at|@) (.+)$`)
)

// readLine reads "Backend Engineer at Curlew Bay, closes next friday, https://…", or the
// company and the title with a comma between them.
func (a *app) readLine(line string) addRead {
	var read addRead
	if link := lineLink.FindString(line); link != "" {
		read.URL = strings.TrimRight(link, ",;")
		line = strings.Replace(line, link, " ", 1)
	}
	var rest []string
	for _, part := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ';' }) {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		if m := lineCloses.FindStringSubmatch(part); m != nil {
			read.Closes = m[1]
		} else if _, ok := tracker.ParseDate(part, a.clock()); ok && read.Closes == "" {
			read.Closes = part
		} else {
			rest = append(rest, part)
		}
	}
	rest = append(rest, "", "")
	if m := lineRoleAt.FindStringSubmatch(rest[0]); m != nil {
		read.Title, read.Company = m[1], m[2]
	} else {
		read.Company, read.Title = rest[0], rest[1]
	}
	switch {
	case read.Company != "" && read.Title != "":
		read.Said = "Read as the " + read.Title + " role at " + read.Company + ". Check the boxes below."
	case read.Company == "" && read.URL != "":
		read.Said = "A link. Fetch the ad, or type the company and title."
	case read.Company != "":
		read.Said = "Now the title, such as “Backend Engineer at " + read.Company + "”."
	default:
		read.Said = "Or fill in the boxes. Company and title are enough."
	}
	return read
}

// takeLine fills the answers the boxes leave empty from the line. Its link is the ad's.
func (a *app) takeLine(r *http.Request, typed map[tracker.FieldKey]string) {
	line := r.FormValue(addLine)
	if !r.Form.Has(addLine) {
		return
	}
	read := a.readLine(line)
	typed[tracker.KeyURL] = read.URL
	for key, said := range map[tracker.FieldKey]string{tracker.KeyTitle: read.Title, tracker.KeyCompany: read.Company, tracker.KeyCloses: read.Closes} {
		if strings.TrimSpace(typed[key]) == "" {
			typed[key] = said
		}
	}
}
