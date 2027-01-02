package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// A part of the Profile that is only a list is shown as one: a line or a word can be added or
// taken away without opening the whole part (store.ProfileList). The Headlines are a form with
// a field for each Track (store.ProfileTable). Anything else keeps its editor.

const (
	profileLinePath      = "/profile/line"
	profileHeadlinesPath = "/profile/headlines"
	headlinesHead        = "| Track | Headline |\n| :-- | :-- |"
)

// profileList is a part as a list. Words are chips, and Lines are rows.
type profileList struct {
	Words *chipsControl
	post
	Lines []profileLine
	Add   string
	Was   string
}

type profileLine struct {
	HTML         template.HTML
	Value, Label string
}

// listText reads a part's text as its list, or nil when it holds anything else.
func listText(part profilePart, text string) *store.ProfileList {
	if l, ok := store.ParseProfileList(text); ok && l.Commas == part.Commas {
		return l
	}
	if l, ok := store.NewProfileList(text, part.Commas); ok {
		return l
	}
	return nil
}

func (a *app) profileListOf(id string, part profilePart, text string) *profileList {
	l := listText(part, text)
	if l == nil {
		return nil
	}
	param, value := part.address()
	p := post{ID: id, Action: a.addressOf(profileLinePath, param, value), Hidden: []hiddenField{{fieldWas, fingerprint(text)}}}
	if part.Commas {
		words := &chipsControl{post: p, Label: part.Name, Empty: "None yet.", Add: part.Add}
		for i, item := range l.Items {
			words.Items = append(words.Items, chip{Value: strconv.Itoa(i), Label: item})
		}
		return &profileList{Words: words}
	}
	out := &profileList{post: p, Add: part.Add}
	for i, item := range l.Items {
		out.Lines = append(out.Lines, profileLine{HTML: proseOf(item), Value: strconv.Itoa(i), Label: strings.ReplaceAll(item, "**", "")})
	}
	return out
}

// changeProfileItems adds what was typed or removes one item, and says what it did.
func changeProfileItems(l *store.ProfileList, form url.Values) (string, error) {
	if at := form.Get(fieldRemove); at != "" {
		i, err := strconv.Atoi(at)
		if err != nil || i < 0 || i >= len(l.Items) {
			return "", errors.New(noSuchSetting)
		}
		gone := l.Items[i]
		l.Remove(i)
		return "Removed " + shortened(strings.ReplaceAll(gone, "**", "")), nil
	}
	typed := []string{oneLine(form.Get(fieldAdd))}
	if l.Commas {
		typed = strings.Split(typed[0], ",")
	}
	added := []string{}
	for _, item := range typed {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		if !slices.ContainsFunc(l.Items, func(x string) bool { return strings.EqualFold(x, item) }) {
			l.Add(item)
			added = append(added, item)
		}
	}
	switch {
	case len(added) > 1:
		return "Added " + joinWords(added), nil
	case len(added) == 1:
		return "Added " + shortened(added[0]), nil
	case strings.TrimSpace(form.Get(fieldAdd)) == "":
		return "", errors.New("write it first")
	}
	return "", errors.New("that is already here")
}

// shortened keeps a whole line out of a message.
func shortened(text string) string {
	const most = 60
	if r := []rune(text); len(r) > most {
		return strings.TrimSpace(string(r[:most])) + "…"
	}
	return text
}

// changeProfileList is POST /profile/line?section=HEADING or ?file=NAME: one line or word
// added or removed.
func (a *app) changeProfileList(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if err := q.ParseForm(); err != nil {
			http.Error(w, profileGone, http.StatusBadRequest)
			return
		}
		target, err := a.listTarget(q)
		if err != nil || target.part.Add == "" {
			http.Error(w, profileGone, http.StatusNotFound)
			return
		}
		id := target.part.id()
		list := listText(target.part, target.text)
		// Each item is named by its place, so the list must be the one that was drawn.
		if list == nil || q.PostForm.Get(fieldWas) != fingerprint(target.text) {
			refuse(w, t, id, errors.New("this list changed since it was drawn. Refresh the page and try again"))
			return
		}
		about, err := changeProfileItems(list, q.PostForm)
		if err != nil {
			refuse(w, t, id, err)
			return
		}
		undo, err := target.write(id, about, list.Text())
		if err != nil && !store.Made(err) {
			refuse(w, t, id, err)
			return
		}
		param, value := target.part.address()
		a.answerProfile(w, t, url.Values{param: {value}}, feedback{Message: about + a.warning(err), Undo: undo})
	}
}

// listTarget is the part a request names, its text, and how to write it. A refusal is worded.
type listTarget struct {
	part  profilePart
	text  string
	write func(id, about, text string) (*undoAction, error)
}

func (a *app) listTarget(q *http.Request) (listTarget, error) {
	if name := q.URL.Query().Get(profileFileParam); name != "" {
		if !slices.Contains(store.EditableProfileFiles(), name) {
			return listTarget{}, store.ErrProfileSection
		}
		_, part := profilePartOf(profileGroups, url.Values{profileFileParam: {name}})
		doc, err := a.workspace.ReadProfileFile(name)
		if err != nil {
			return listTarget{}, err
		}
		text, err := doc.Text()
		return listTarget{part, text, func(id, about, text string) (*undoAction, error) {
			_, undo, err := a.changeProfileFile(part, doc, undoTarget{setting: id}, about, text)
			return undo, err
		}}, err
	}
	read, part, err := a.sectionToWrite(q)
	if err != nil {
		return listTarget{}, err
	}
	return listTarget{part, read.rawText(slices.Index(read.keys, part.Heading)), func(id, about, text string) (*undoAction, error) {
		undo, err := a.changeMaster(read, masterChange{id: id, label: about, write: a.sectionWrite(read, part, text)})
		if err != nil && !store.Made(err) {
			return nil, errors.New(profileRefusal(err))
		}
		return undo, err
	}}, nil
}

// headlineRows are the Headlines table with a row for every Track that has none yet.
func (a *app) headlineRows(text string) (*store.ProfileTable, bool) {
	table, ok := store.ParseProfileTable(text, headlinesHead)
	if !ok {
		return nil, false
	}
	tracks, err := a.workspace.Tracks()
	if err != nil {
		return nil, false
	}
	for _, track := range tracks {
		if !slices.ContainsFunc(table.Rows, func(r store.ProfilePair) bool { return strings.EqualFold(r.Name, track) }) {
			table.Rows = append(table.Rows, store.ProfilePair{Name: track})
		}
	}
	return table, true
}

// headlinesForm makes the page a field for each Track, or reports false when the part holds
// more than the table.
func (a *app) headlinesForm(page *profileSection, part profilePart, text string) bool {
	table, ok := a.headlineRows(text)
	if !ok {
		return false
	}
	if len(table.Rows) == 0 {
		page.Text = &profileText{Empty: "None yet. Add a Track in Settings, and it gets a headline here."}
		return true
	}
	e := profileEditor{post: post{Action: a.addressOf(profileHeadlinesPath, profileSectionParam, part.Heading)}, Was: fingerprint(text), Commit: "Save headlines"}
	for i, row := range table.Rows {
		e.Fields = append(e.Fields, profileField{Wide: true, field: field{ID: "headline-" + strconv.Itoa(i), Name: headlineField(i), Label: row.Name, Value: row.Value}})
	}
	page.editor(a, part, e)
	page.Editor.Back, page.Editor.Note = "", ""
	return true
}

func headlineField(i int) string { return "headline-" + strconv.Itoa(i) }

// saveHeadlines is POST /profile/headlines?section=HEADING.
func (a *app) saveHeadlines(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		read, part, err := a.sectionToWrite(q)
		if err != nil || part.Name != partHeadlines || q.ParseForm() != nil {
			http.Error(w, profileGone, http.StatusNotFound)
			return
		}
		text := read.rawText(slices.Index(read.keys, part.Heading))
		table, ok := a.headlineRows(text)
		// A field is a place in the table, so it must be the table that was drawn.
		if !ok || q.PostForm.Get(fieldWas) != fingerprint(text) {
			refuse(w, t, part.id(), errors.New("your headlines or Tracks changed since this was drawn. Copy what you typed, refresh the page and try again"))
			return
		}
		for i := range table.Rows {
			table.Rows[i].Value = oneLine(q.PostForm.Get(headlineField(i)))
		}
		table.Rows = slices.DeleteFunc(table.Rows, func(r store.ProfilePair) bool { return r.Value == "" })
		at := url.Values{profileSectionParam: {part.Heading}}
		if table.Text() == text {
			a.answerProfile(w, t, at, feedback{Message: "No changes to " + part.Name})
			return
		}
		undo, err := a.changeMaster(read, masterChange{id: part.id(), label: part.Name + " saved", write: a.sectionWrite(read, part, table.Text())})
		if err != nil && !store.Made(err) {
			refuse(w, t, part.id(), errors.New(profileRefusal(err)))
			return
		}
		a.answerProfile(w, t, at, feedback{Message: part.Name + " saved" + a.warning(err), Undo: undo})
	}
}

// changeProfileFile writes one Profile file as read, and records its Undo.
func (a *app) changeProfileFile(part profilePart, doc store.ProfileDoc, target undoTarget, about, text string) (edit store.ProfileFileEdit, undo *undoAction, err error) {
	undo = a.undoLog.changeOf(target, func() (string, undoFunc) {
		edit, err = a.workspace.WriteProfileFile(part.File, text, doc.Revision())
		if err != nil && !store.Made(err) || !edit.Changed() {
			return "", nil
		}
		return "Profile · " + about, a.profileFileUndo(part.File, edit)
	})
	if err != nil && !store.Made(err) {
		err = errors.New(profileFileRefusal(part.File, err))
	}
	return edit, undo, err
}
