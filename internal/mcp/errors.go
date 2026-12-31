package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Code is one of the stable error codes of docs/reference/mcp.md.
type Code string

const (
	NotFound       Code = "not_found"
	Malformed      Code = "malformed"
	Refused        Code = "refused"
	Invalid        Code = "invalid"
	GateFailed     Code = "gate_failed"
	ExternalFailed Code = "external_failed"
)

const reasonCannotRead = "cannot be read"

// Error is a failed tool call as the client sees it. Path and Reason are shown to the
// client, so neither may carry anything read from a file (ADR-0005).
type Error struct {
	Code Code
	// Path is the file or folder the failure is about, or "".
	Path   string
	Reason string
	// guardrail is the AI guardrail that refused the call, for the activity log, or "".
	guardrail Guardrail
	// rehearsed marks the write a rehearsal refused (rehearse), which no client sees.
	rehearsed bool
}

// shownFrom is e as the client may see it: a path under root, which may hold the Owner's
// account name, is named relative to it (jobs/SWE/acme-…), as a result names it, and any
// other under the Owner's home folder from ~. The path is kept, so the client can still act.
func (e *Error) shownFrom(root string) *Error {
	home, _ := os.UserHomeDir()
	shown := *e
	if shown.Path = hidePrivatePaths(e.Path, root, home); shown.Path != e.Path {
		shown.Path = filepath.ToSlash(shown.Path) // slashed, as results name files
	}
	shown.Reason = hidePrivatePaths(e.Reason, root, home)
	return &shown
}

// hidePrivatePaths names what text holds under root relative to it, and what it holds
// under home from ~. Each folder is matched as given and with its links resolved, as a path
// from filepath.EvalSymlinks names it.
func hidePrivatePaths(text, root, home string) string {
	for _, swap := range []struct{ dir, as string }{{root, ""}, {home, "~"}} {
		if swap.dir == "" || !filepath.IsAbs(swap.dir) {
			continue
		}
		dirs := []string{filepath.Clean(swap.dir)}
		if resolved, err := filepath.EvalSymlinks(swap.dir); err == nil && resolved != dirs[0] {
			dirs = append(dirs, resolved)
		}
		for _, dir := range dirs {
			text = replacePath(text, dir, swap.as)
		}
	}
	return text
}

// replacePath swaps dir for as where it begins a path in text: dir itself, or dir followed
// by a separator. A longer name that only starts with dir (dir-old) is left alone.
func replacePath(text, dir, as string) string {
	var out strings.Builder
	for {
		i := strings.Index(text, dir)
		if i < 0 {
			out.WriteString(text)
			return out.String()
		}
		rest := text[i+len(dir):]
		out.WriteString(text[:i])
		switch {
		case strings.HasPrefix(rest, string(filepath.Separator)) && as == "":
			rest = rest[1:] // jobs/SWE/…, not /jobs/SWE/…
		case strings.HasPrefix(rest, string(filepath.Separator)):
			out.WriteString(as)
		case rest == "" || !isPathRune(rest[0]):
			if as == "" {
				out.WriteString(".")
			} else {
				out.WriteString(as)
			}
		default:
			out.WriteString(dir)
		}
		text = rest
	}
}

// isPathRune reports whether b may go on a file name, so dir is only part of a longer one.
func isPathRune(b byte) bool {
	return b != ' ' && b != ':' && b != '"' && b != '\'' && b != ',' && b != ')' && b != '\n'
}

func (e *Error) Error() string {
	if e.Path == "" {
		return e.Reason
	}
	return e.Path + ": " + e.Reason
}

// toError gives err a code and a message built here. An error's own text is never passed
// on, because the store's parse errors can quote the file they failed on.
func toError(err error) *Error {
	var own *Error
	var parse *store.ParseError
	var tracks *store.TrackListError
	var path *fs.PathError
	var link *os.LinkError
	var notReady *tracker.NotReadyError
	var changed *tracker.ChangedError
	var rules *store.RulesError
	var answers *store.FormAnswersError
	var unfinished *store.UnfinishedError
	var form *store.FormRecordError
	switch {
	case errors.As(err, &own):
		return own
	case errors.As(err, &unfinished):
		return &Error{Code: ExternalFailed, Reason: unfinished.Error()} // names a file, never its contents
	case errors.As(err, &path) && errors.Is(err, store.ErrNotDurable):
		return &Error{Code: ExternalFailed, Path: path.Path, Reason: store.ErrNotDurable.Error() + ". Check the disk, then retry"}
	case errors.Is(err, store.ErrConflict):
		return &Error{Code: Refused, Reason: "another program kept changing the Application, so the change was not made. Read the Application again and retry"}
	case errors.As(err, &path) && errors.Is(err, store.ErrLocked):
		return &Error{Code: Refused, Path: path.Path, Reason: "another program is still writing to the Workspace, so the change was not made. Wait a moment and retry"}
	case errors.Is(err, store.ErrCannotLock):
		return &Error{Code: Refused, Reason: store.ErrCannotLock.Error()}
	case errors.Is(err, store.ErrUpgradedWhileOpen):
		return &Error{Code: Refused, Reason: "Rolecall was updated while this session was open, so nothing was changed. Ask the Owner to reconnect the Rolecall MCP server or restart the AI client, then retry"}
	case errors.Is(err, store.ErrReplacedMeanwhile):
		return &Error{Code: ExternalFailed, Reason: store.ErrReplacedMeanwhile.Error()}
	case errors.Is(err, store.ErrDatabaseReplaced):
		return &Error{Code: Refused, Reason: store.ErrDatabaseReplaced.Error()}
	case errors.Is(err, store.ErrReplacedChanged):
		// Not every one names its file; the tool that called does then.
		refused := &Error{Code: Refused, Reason: store.ErrReplacedChanged.Error()}
		if errors.As(err, &path) {
			refused.Path = path.Path
		}
		return refused
	case errors.As(err, &changed):
		return &Error{Code: Refused, Path: changed.Folder, Reason: "changed since it was read, so nothing was done. Read the Application again and retry"}
	case errors.As(err, &form):
		if form.Invalid {
			return &Error{Code: Invalid, Reason: form.Reason}
		}
		return &Error{Code: Refused, Reason: form.Reason}
	case errors.Is(err, store.ErrNoFormRecord):
		return &Error{Code: NotFound, Reason: store.ErrNoFormRecord.Error()}
	case errors.Is(err, store.ErrSubmission):
		return &Error{Code: Refused, Reason: store.ErrSubmission.Error()}
	case errors.Is(err, store.ErrNoNewSent):
		return &Error{Code: Refused, Reason: "this move saves no new sent/, so there is nowhere to record application_id. Move without it"}
	case errors.Is(err, tracker.ErrUnsentClose):
		return &Error{Code: Refused, Reason: tracker.ErrUnsentClose.Error()}
	case errors.Is(err, tracker.ErrNotDismissable):
		return &Error{Code: Refused, Reason: "only a Lead or a Draft can be Dismissed"}
	case errors.As(err, &notReady):
		return &Error{Code: Refused, Reason: "the Documents are not Ready (" + notReady.Missing + "). Build them first, or pass force when the Owner says to move it anyway"}
	case errors.As(err, &parse):
		reason := reasonCannotRead
		if parse.Line > 0 {
			reason = fmt.Sprintf("line %d cannot be read", parse.Line)
		}
		return &Error{Code: Malformed, Path: parse.Path, Reason: reason}
	case errors.As(err, &rules):
		return &Error{Code: Malformed, Path: rules.Path, Reason: rules.Reason} // names a key, never a value
	case errors.As(err, &answers):
		reason := answers.Reason
		if answers.Line > 0 {
			reason = fmt.Sprintf("line %d: %s", answers.Line, reason) // names a key, never a value
		}
		return &Error{Code: Malformed, Path: answers.Path, Reason: reason}
	case errors.As(err, &tracks):
		return &Error{Code: Malformed, Path: tracks.Path, Reason: "the tracks list is not valid"}
	case errors.As(err, &path) && errors.Is(err, store.ErrLinked):
		return &Error{Code: Refused, Path: path.Path, Reason: store.ErrLinked.Error()}
	case errors.As(err, &path) && errors.Is(err, store.ErrOutsideWorkspace):
		return &Error{Code: Invalid, Path: path.Path, Reason: store.ErrOutsideWorkspace.Error()}
	case errors.As(err, &path) && errors.Is(err, fs.ErrNotExist):
		return &Error{Code: NotFound, Path: path.Path, Reason: "does not exist"}
	case errors.As(err, &path):
		return &Error{Code: ExternalFailed, Path: path.Path, Reason: "cannot be accessed"}
	case errors.As(err, &link):
		return &Error{Code: ExternalFailed, Path: link.New, Reason: "cannot be written"}
	}
	return &Error{Code: ExternalFailed, rehearsed: store.WouldWrite(err), Reason: "the tool failed; the detail is withheld because it may quote a file. Run `rolecall doctor` to check the Workspace"}
}

// codedErrors gives every failed tool call the same body: {"code": ..., "message": ...}.
func codedErrors(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		result, err := next(ctx, method, req)
		call, ok := result.(*sdk.CallToolResult)
		if !ok || call == nil || !call.IsError {
			return result, err
		}
		var coded *Error
		if !errors.As(call.GetError(), &coded) {
			// Only the SDK's argument check fails without one. It quotes the client's
			// own arguments, not a file.
			coded = &Error{Code: Invalid, Reason: fmt.Sprint(call.GetError())}
		}
		body, err := json.Marshal(struct {
			Code    Code   `json:"code"`
			Message string `json:"message"`
		}{coded.Code, coded.Error()})
		if err != nil {
			return nil, err
		}
		call.Content = []sdk.Content{&sdk.TextContent{Text: string(body)}}
		return call, nil
	}
}
