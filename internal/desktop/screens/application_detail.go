package screens

import (
	"bytes"
	"errors"
	"html/template"
	"os"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// What the screens read of one Application: its text files as prose, its people and its words.

// The Markdown files of an Application a screen reads, as the side rail lists them.
const (
	fileJD       = "jd.md"
	fileFit      = "fit.md"
	fileGaps     = "gaps.md"
	fileResume   = "resume.md"
	fileLetter   = "cover-letter.md"
	fileNotes    = "notes.md"
	fileAnswers  = "answers.md"
	fileFollowUp = "follow-up.md"
	filePrep     = "prep.md"
)

var markdownFiles = []string{fileJD, fileFit, fileGaps, fileResume, fileLetter, fileNotes, filePrep, fileFollowUp, fileAnswers}

const (
	// gone answers a request for an Application or a file that is not there any more.
	gone = "That is not there any more. Reload the page."
)

// document is one file as a page shows it: its HTML, or a line saying why not.
type document struct {
	HTML  template.HTML
	Empty string
}

// personView is one Person of the Application. Href is how to reach them, when that is a
// link, and Edit the dialog that changes them.
type personView struct{ Name, Detail, Reach, Href, Edit string }

// dialogHref is the address of a dialog or an action about one Application.
func (a *app) dialogHref(path, id string, more ...string) string {
	return a.addressOf(path, append([]string{paramApp, id}, more...)...)
}

// chosen is the Application an address names, read now, or false for one that is not
// there, cannot be read or leads outside jobs/. The id is hostile.
func (a *app) chosen(id string) (store.Application, bool) {
	folder := a.folderOf(id)
	if folder == "" || !store.MetaInJobs(a.workspace.Root(), folder) {
		return store.Application{}, false
	}
	r, err := a.workspace.ScanFolder(folder)
	if err != nil || r == nil || r.Malformed != nil {
		return store.Application{}, false
	}
	return *r, true
}

// readingText is a file's text, and a line to show instead when there is a file that
// cannot be shown. A missing one is no text and no line.
func (a *app) readingText(folder, name string) (text []byte, problem string) {
	text, err := a.workspace.ReadText(folder, name)
	switch {
	case err == nil:
		return text, ""
	case errors.Is(err, os.ErrNotExist):
		return nil, ""
	case errors.Is(err, store.ErrTextTooLarge):
		return nil, name + " is too large to show here."
	}
	return nil, name + " can’t be read. A link is not followed."
}

// untitled is a file without the title it opens with, for a page that has its own heading for it.
func untitled(text []byte) []byte {
	text = bytes.TrimLeft(frontMatterless(text), " \t\r\n")
	if first, rest, _ := bytes.Cut(text, []byte("\n")); bytes.HasPrefix(first, []byte("# ")) {
		return rest
	}
	return text
}

// section is a file as a part of the record: document without the file's own title.
func (a *app) section(folder, name string) document {
	text, problem := a.readingText(folder, name)
	if problem != "" {
		return document{Empty: problem}
	}
	if text = untitled(text); strings.TrimSpace(string(text)) == "" {
		return document{}
	}
	return document{HTML: prose(text)}
}

// adWord words an ad-fact value the meta.yml reader keeps as one token: "not-offered" as
// "Not offered". The reference shows each value in words, not its stored spelling.
func adWord(value string) string {
	words := strings.NewReplacer("-", " ", "_", " ").Replace(value)
	if words == "" {
		return ""
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

func closeReason(r store.Application) string {
	if label := tracker.CloseReasonLabel(r.CloseReason); label != "" {
		return label
	}
	return "No reason recorded"
}

// fullDate is a date in full: "25 Sep 2026".
const fullDate = "2 Jan 2006"

func peopleOf(r store.Application) []personView {
	var out []personView
	for _, c := range r.Contacts {
		p := personView{Name: c.Name, Detail: c.Role, Reach: c.Reach()}
		if p.Name == "" {
			p.Name = c.Role
			p.Detail = ""
		}
		switch {
		case c.Email != "" && !strings.ContainsAny(c.Email, "?&# "):
			p.Href = "mailto:" + c.Email
		case c.Email == "":
			p.Href = webAddress(c.URL)
		}
		out = append(out, p)
	}
	return out
}

// adRow is one fact of the ad.
type adRow struct{ Label, Value, Warn, Href string }

// adFull is jd_completeness for an ad whose whole text is kept.
const adFull = "full"

// changedNow tells every open page that an Application was just written, without waiting
// for the watcher.
func (a *app) changedNow(id string) { a.hub.broadcast(changed([]string{id})) }
