package store

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// importStop is one file that stops the import of an old Workspace. Its text is what the
// Owner is shown: the file, the line if one is at fault, what is wrong and what to do.
type importStop struct {
	path    string
	line    int
	why, do string
	err     error
}

func (e *importStop) Error() string {
	where := e.path
	if e.line != 0 {
		where = fmt.Sprintf("%s:%d", e.path, e.line)
	}
	return DisplayText(fmt.Sprintf("%s: %s. %s, then open the Workspace again", where, e.why, e.do))
}

func (e *importStop) Unwrap() error { return e.err }

// advised is an error that knows what the Owner does about it, the line at fault when err
// does not name one, and the file at fault when it is not the one being imported.
type advised struct {
	err  error
	path string
	do   string
	line int
}

// Error is the whole message when the error names its own file, since outside an import
// nothing adds the rest.
func (e *advised) Error() string {
	if e.path == "" {
		return e.err.Error()
	}
	where := e.path
	if e.line != 0 {
		where = fmt.Sprintf("%s:%d", e.path, e.line)
	}
	return fmt.Sprintf("%s: %s. %s", where, e.err, e.do)
}
func (e *advised) Unwrap() error { return e.err }

// What the Owner does about a file, where the reason alone does not say.
const (
	fixLine     = "Correct that line in a text editor"
	fixFile     = "Correct that file in a text editor"
	fixNewer    = "Update Rolecall"
	fixUTF8     = "Save it as UTF-8 text"
	fixNUL      = "Put back a plain-text copy of it, or remove its NUL characters"
	fixHistory  = "Add the Statuses it had: replace any status_log line with \"status_log:\" alone, and under it put one to a line, such as \"  - {status: Applied, at: 2026-01-31}\""
	fixLineEnds = "Save it as UTF-8 text with Unix (LF) line endings and a newline at the end"
	fixNested   = "Delete the extra field from that line"
	fixLink     = "Replace the link with an ordinary copy of what it points to, or move it out of the Workspace folder"
)

// stopImport says that the file at path stopped the import with err. An error that already
// names its file, or that only says the Workspace changed meanwhile, comes back as it is.
func stopImport(path string, err error) error {
	var stopped *importStop
	if err == nil || errors.Is(err, errChanged) || errors.As(err, &stopped) {
		return err
	}
	stop := &importStop{path: path, why: err.Error(), err: err}
	var record *ParseError
	var answers *FormAnswersError
	var file *os.PathError
	switch {
	case errors.As(err, &record):
		stop.line, stop.why = record.Line, record.Reason.Error()
	case errors.As(err, &answers):
		stop.line, stop.why = answers.Line, answers.Reason
	case errors.As(err, &file):
		// The file the system could not read, which may not be the one being imported.
		stop.path, stop.why = file.Path, file.Err.Error()
	}
	stop.why = strings.TrimPrefix(stop.why, path+": ")
	var known *advised
	if errors.As(err, &known) {
		stop.do = known.do
		if known.path != "" {
			stop.path, stop.why = known.path, known.err.Error()
		}
		if known.line != 0 {
			stop.line = known.line
		}
	}
	switch {
	case stop.do != "":
	case strings.Contains(stop.why, "newer than this version"):
		stop.do = fixNewer
	case strings.HasPrefix(stop.why, "missing "+keyTitle), strings.HasPrefix(stop.why, "missing "+keyCompany),
		strings.HasPrefix(stop.why, "missing "+keyTrack):
		// No line is at fault: the one that is wanted is not there, or is empty.
		stop.line = 0
		stop.do = fmt.Sprintf("Add a %s: line to that file, or fill in the empty one", strings.TrimPrefix(stop.why, "missing "))
	case strings.HasPrefix(stop.why, "expected UTF-8, LF"):
		stop.line, stop.do = 0, fixLineEnds
	case stop.line != 0:
		stop.do = fixLine
	default:
		stop.do = fixFile
	}
	return stop
}
