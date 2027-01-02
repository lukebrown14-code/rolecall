package screens

// The values the shared parts in templates/parts.html and templates/shared/ take. A screen fills them; the
// parts draw them. Every Href is an address built with app.path.

// link is a text link.
type link struct{ Label, Href string }

// searchField is a queue's Filter box. Name is its accessible name.
type searchField struct{ Label, Name, Value, Placeholder string }

// inputKind is what a field takes: an input's type, or kindTextarea.
type inputKind string

// The kinds a screen needs. The zero value is a line of text.
const (
	kindEmail    inputKind = "email"
	kindURL      inputKind = "url"
	kindNumber   inputKind = "number"
	kindTextarea inputKind = "textarea"
)

// field is a labelled input. Error replaces Hint, marks the input invalid and takes focus.
type field struct {
	ID, Name, Label, Value   string
	Kind                     inputKind
	Placeholder, Hint, Error string
	Required, Autofocus      bool
	Optional                 bool // says so beside the label
}

// choice is one option of a selectBox.
type choice struct{ Value, Label string }

// selectBox is a native select. Bare draws it with no visible label, as in the queue; its
// Label is then the accessible name.
type selectBox struct {
	ID, Name, Label string
	Options         []choice
	Selected        string
	Hint, Error     string
	Bare            bool
	Focus           bool
}

// dialogActions ends a dialog's form: Commit is the label of its one button. Error says
// why the last try was refused; the form then holds a draft, which closing asks about.
type dialogActions struct{ Commit, Error string }

// undoAction is a change that can be undone: Label names it and its Application, and Href
// takes the POST that undoes it. Setting is the id of the setting it changed, if it was one.
type undoAction struct {
	Label, Href, Setting string
	seq                  uint64
}

// feedbackAction is an action button on a feedback toast, such as Reveal.
type feedbackAction struct {
	Label, Href, AriaLabel string
}

// feedback is the message a successful write answers with.
type feedback struct {
	Message string
	Undo    *undoAction     // nil when the change cannot be undone
	Action  *feedbackAction // nil when there is no extra toast button
	// Where is the screen and view a changed Application went to, when the change took it
	// out of the list the Owner is on.
	Where *link
	// Quiet has the message read out but not shown, when the page says it where the change
	// was made.
	Quiet bool
	// moved is the Application a change moved, so answerChange can tell whether it left
	// the list and fill Where.
	moved   string
	changed string // the Application an edit or a follow-up was about
	said    string // what its row on Today then says, for a change with words of its own
}

// emptyState is a screen or pane with nothing to show. Primary is the one action the
// design draws as a button (the Add form on first run); Actions are the quiet links.
type emptyState struct {
	Heading, Text string
	Clear         string
	Primary       *emptyAction
	Actions       []link
}

// errorState is a file that could not be used: File is its path, Line 0 when unknown, and
// Reason the rule the failing line broke ("" when there is none to name). Rescan draws the
// Rescan button, for a record that will read again once the file is fixed. Edit, when set,
// opens the broken file in the Owner's Editor at the line.
type errorState struct {
	Heading, Problem, File, Reason string
	Line                           int
	Rescan                         bool
	Edit                           *editorButton
	Actions                        []link
}
