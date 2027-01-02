package screens

// The values the shared parts in templates/parts.html and templates/shared/ take. A screen fills them; the
// parts draw them. Every Href is an address built with app.path.

// link is a text link.
type link struct{ Label, Href string }

// splitFrame is what templates/split.html needs; a queue screen's data embeds it.
type splitFrame struct {
	// Record is the id of the Application the record pane shows, so live refresh can tell
	// when to re-read it. Empty when it shows none.
	Record string
	// ListFirst makes a narrow window show the queue rather than the record.
	ListFirst bool
}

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

// readingTab is one of a tabStrip. ID is unique on the page.
type readingTab struct {
	ID, Label, Href string
	Count           int
}

// tabStrip is the reading tabs. Current is the ID of the open one, and Target the
// selector of the element a tab swaps.
type tabStrip struct {
	Label, Target, Current string
	Tabs                   []readingTab
}

// queueRow is one Application in a queue. Meter, when set, takes Tag's place.
type queueRow struct {
	Move                                                        string
	Track, Fit, Interest, Salary, Arrangement, Deadline, Source string
	App, Href                                                   string
	Company, Title                                              string
	Tag                                                         string // the Status, or the Fit
	Meter                                                       *meter
	Task                                                        string // what to do, in the action colour
	When                                                        string // Pipeline's action date or urgency
	Note                                                        string // quiet metadata
	Detail                                                      string // a date, at the row's end
	Current                                                     bool
	// Pick draws the row's bulk-selection checkbox (the work lists, bulk.go).
	Pick bool
}

// meter is a segmented count of Done out of Total. Label says it in words.
type meter struct {
	Done, Total int
	Label       string
}

// Segments is one entry for each segment, true where filled.
func (m meter) Segments() []bool { return segments(m.Done, m.Total) }

// stripSegments is the most segments a report strip draws: more would be thinner than the
// gaps between them.
const stripSegments = 40

// reportRow is one line of a report: Count of Total, as a number and a strip.
type reportRow struct {
	Label        string
	Count, Total int
}

// Segments scales a large Total down to stripSegments, keeping the rows of one report on
// the same scale. A count above none shows at least one segment, and one short of the
// total never looks whole.
func (r reportRow) Segments() []bool {
	count, total := r.Count, r.Total
	if total > stripSegments {
		count = (count*stripSegments + total/2) / total
		if r.Count > 0 {
			count = max(count, 1)
		}
		if r.Count < total {
			count = min(count, stripSegments-1)
		}
		total = stripSegments
	}
	return segments(count, total)
}

func segments(filled, total int) []bool {
	all := make([]bool, max(total, 0))
	for i := range all {
		all[i] = i < filled
	}
	return all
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
	moved          string
	changed        string // the Application an edit or a follow-up was about
	failedFollowUp string // show the failure beside this record’s retry button
}

// emptyState is a screen or pane with nothing to show. Primary is the one action the
// design draws as a button (the Add form on first run); Actions are the quiet links.
// Setup is the read-only internal/doctor summary shown on first run, or nil.
type emptyState struct {
	Heading, Text string
	Clear         string
	Primary       *emptyAction
	Actions       []link
	Setup         *setupSummary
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
