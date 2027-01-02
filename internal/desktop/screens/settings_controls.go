package screens

import (
	"cmp"
	"hash/fnv"
	"net/http"
	"strconv"
	"strings"
)

// The controls Settings is made of. Each is its own small form: a button, switch or select
// saves at once, and a typed field offers Save once it is edited. templates/settings/controls.html
// draws them.

// setting is one thing the Owner can change: what it is, why it matters, its controls and,
// below them, what the last save or refusal said.
type setting struct {
	// ID is unique on the page and safe in a CSS selector. It names the row's status line
	// and starts the id of every control in it.
	ID         string
	Heading    string // a section heading above the row, when set
	About      string // what the heading is for
	Label, Why string
	Switch     *switchControl // at the end of the label's line
	Controls   []control
	// Inside are settings that belong to the choice above them, drawn under it.
	Inside  []setting
	Warning string
	// More are the controls few need, folded under MoreTitle.
	More      []control
	MoreTitle string
	// Saved is the Undo for the change this row just made, or nil.
	Saved *undoAction
}

// control is one line of a setting. What it sets is drawn side by side; most set one.
type control struct {
	Choice  *choiceControl
	Chips   *chipsControl
	Typed   *typedControl
	Select  *selectControl
	Check   *checkControl
	Actions []rowAction
	Items   []string // a list to read, not change
	Note    string
	// Tags are short states before the actions.
	Tags []tag
}

// tag is a short state; Good colours it as one that works.
type tag struct {
	Text string
	Good bool
}

// post is where a control's form goes and what it carries unseen. Row is the setting it is
// in, when a setting has more than one form and so ID cannot be the setting's own.
type post struct {
	ID, Row, Action string
	Hidden          []hiddenField
}

// Status is the id of the line that answers the form.
func (p post) Status() string { return "status-" + cmp.Or(p.Row, p.ID) }

// choiceControl is a short set of buttons that save at once. On marks what is in effect; a
// set that allows several is marked by each option naming what pressing it does.
type choiceControl struct {
	post
	Label   string // the group's accessible name
	Options []choiceOption
	// Several is a set that allows more than one, drawn as separate boxes rather than joined.
	Several bool
}

type choiceOption struct {
	ID, Name, Value, Label string
	On                     bool
}

// chipsControl is a list with a Remove on each entry and a field that adds one.
type chipsControl struct {
	post
	Label, Empty string
	Items        []chip
	Add          string // the add field's label and placeholder
}

type chip struct{ Value, Label string }

// typedControl is one or two fields saved together. Was fingerprints the values drawn, so a
// save can tell that someone else changed them meanwhile.
type typedControl struct {
	post
	Inputs []typedInput
	Was    string
	// Commit replaces the Save button where saving is also a choice.
	Commit []choiceOption
}

type typedInput struct {
	ID, Name, Value   string
	Label             string // the accessible name; the row's label shows on screen
	Unit, Placeholder string
	Lead              string // words before the field
	Number, Area      bool
}

// switchControl turns one thing on or off. Value is what pressing it asks for.
type switchControl struct {
	post
	Name, Value, Label, State string
	On                        bool
}

// checkControl is a labelled checkbox that saves at once. Value is what a click asks for.
type checkControl struct {
	post
	Name, Value, Label string
	On                 bool
}

type selectControl struct {
	post
	Name, Label, Selected string
	Options               []choice
}

// Form fields every typed control uses.
const (
	fieldAdd    = "add"
	fieldRemove = "remove"
	fieldWas    = "was"
	fieldOver   = "over"
)

// choices is a one-of control. selected may match no option, when nothing is chosen yet.
func choices(p post, label, name string, options []choice, selected string) control {
	c := &choiceControl{post: p, Label: label}
	for i, o := range options {
		c.Options = append(c.Options, choiceOption{ID: p.ID + "-" + strconv.Itoa(i), Name: name, Value: o.Value, Label: o.Label, On: o.Value == selected})
	}
	return control{Choice: c}
}

// toggles is a several-of control: pressing an option adds or removes it.
func toggles(p post, label string, options []choice, on func(string) bool) control {
	c := &choiceControl{post: p, Label: label, Several: true}
	for i, o := range options {
		name := fieldAdd
		if on(o.Value) {
			name = fieldRemove
		}
		c.Options = append(c.Options, choiceOption{ID: p.ID + "-" + strconv.Itoa(i), Name: name, Value: o.Value, Label: o.Label, On: on(o.Value)})
	}
	return control{Choice: c}
}

// typed is a one-field control under the row's own label.
func typed(p post, in typedInput) control {
	in.ID, in.Name = p.ID+"-value", fieldValue
	return control{Typed: &typedControl{post: p, Inputs: []typedInput{in}, Was: fingerprint(in.Value)}}
}

// fingerprint stands for a value in a form without repeating it. Browsers send line breaks
// as CRLF and values are trimmed when saved, so neither counts as a change.
func fingerprint(values ...string) string {
	h := fnv.New64a()
	for _, v := range values {
		_, _ = h.Write([]byte(strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n")) + "\x00"))
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

// overtaken reports whether the values a typed control showed are no longer the ones in
// force. Saving again from the conflict note names the newer values, and goes through.
func overtaken(r *http.Request, now ...string) bool {
	was, current := r.FormValue(fieldWas), fingerprint(now...)
	return was != "" && was != current && r.FormValue(fieldOver) != current
}

// cssID makes an id out of an Owner's own name for something, which may hold anything.
func cssID(name string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return "n" + strconv.FormatUint(h.Sum64(), 36)
}

// refusal is what a row's status line says when nothing was saved: why, or for a request
// that was never going to save anything, what it found (Note). Now is set when the value
// changed meanwhile: the Owner then picks which to keep. Field names the one at fault, when
// the form has others.
type refusal struct {
	ID, Error string
	Note      string
	Now, Over string
	Form      string
	Field     string
}
