package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ActivityFile is the Workspace's activity log (ADR-0019): one JSON line for each MCP call
// that writes or reaches the web, and each failure that has no page to show it. It holds
// no Workspace contents, nothing a client sent and no address beyond its host.
const ActivityFile = ".rolecall-activity.log"

// activityKept is the log a full one is renamed to; the one before it is dropped.
const activityKept = ActivityFile + ".1"

// activityLimit is how large the log grows before it is renamed to activityKept, so the
// two together stay under about twice this.
const activityLimit = 256 << 10

// activityErrorLimit is the most characters of an error a record keeps.
const activityErrorLimit = 300

// activityHostLimit is the most hosts a record lists; past it the last entry says how many
// more there were.
const activityHostLimit = 50

// Activity is one record in the activity log.
type Activity struct {
	At time.Time `json:"at"`
	// Event is what happened: mcp_tool, fetch, http_error, background or guardrail (the Owner
	// changed the mode of one).
	Event string `json:"event"`
	// Source is the tool, route or background task.
	Source string `json:"source"`
	// Application is the Application's id (Track/slug), when there is one.
	Application string `json:"application,omitempty"`
	// Host is the host a fetch named, never its path or query string.
	Host string `json:"host,omitempty"`
	// Hosts are the hosts a tool that reaches the web contacted, sorted, at most
	// activityHostLimit of them.
	Hosts []string `json:"hosts,omitempty"`
	// File and Version name the Profile file a write changed, and the version it recorded:
	// never its contents. Version alone is a professional fact's.
	File    string `json:"file,omitempty"`
	Version int64  `json:"version,omitempty"`
	// Settings are the keys of the settings a write changed: never their values.
	Settings []string `json:"settings,omitempty"`
	// Guardrail is the name of the AI guardrail that refused a call, had the Owner asked about
	// it or whose mode changed, and Mode the mode it was changed to.
	Guardrail string        `json:"guardrail,omitempty"`
	Mode      GuardrailMode `json:"mode,omitempty"`
	// Outcome is ok, asked when the call ended with a question for the Owner, or a short
	// failure code.
	Outcome string `json:"outcome"`
	// Error is the failure as its caller described it, with any address cut to its host.
	Error string `json:"error,omitempty"`
}

// activityLog appends to one Workspace's log. It never takes the Workspace lock, so a
// record cannot hold up a write; its own mutex keeps this process's lines whole and in
// order, and O_APPEND keeps them apart from another process's.
type activityLog struct {
	mu   sync.Mutex
	path string
}

// RecordActivity appends a to the activity log, stamping it now when At is zero. It is
// best effort: a log that cannot be written loses the record, and the call it describes
// is not failed for it.
func (s *Store) RecordActivity(a Activity) {
	if s == nil || s.activity == nil {
		return
	}
	if a.At.IsZero() {
		a.At = time.Now()
	}
	a.At = a.At.UTC()
	a.Error = activityError(a.Error)
	a.Hosts = activityHosts(a.Hosts)
	line, err := json.Marshal(a)
	if err != nil {
		return
	}
	_ = s.activity.appendLine(append(line, '\n'))
}

func (l *activityLog) appendLine(line []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	info, err := os.Lstat(l.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return errors.New("expected a regular activity log")
	case info.Size()+int64(len(line)) > activityLimit:
		// Another process may rotate at the same moment; at worst a few lines are lost.
		if err := os.Rename(l.path, filepath.Join(filepath.Dir(l.path), activityKept)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	file, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, privateFileMode)
	if err != nil {
		return err
	}
	_, err = file.Write(line)
	return errors.Join(err, file.Close())
}

var addressPattern = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

// activityError is text cut to one line of at most activityErrorLimit characters, each
// address in it cut to its host.
func activityError(text string) string {
	text = hostOnly(text)
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > activityErrorLimit {
		text = string([]rune(text)[:activityErrorLimit]) + "…"
	}
	return text
}

// hostOnly is text with each address in it cut to its host.
func hostOnly(text string) string {
	return addressPattern.ReplaceAllStringFunc(text, func(link string) string {
		if u, err := url.Parse(link); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return "<address>"
	})
}

// activityHosts is hosts sorted without repeats, cut to activityHostLimit with a count of
// the rest.
func activityHosts(hosts []string) []string {
	hosts = slices.Compact(slices.Sorted(slices.Values(hosts)))
	if len(hosts) > activityHostLimit {
		more := len(hosts) - activityHostLimit
		hosts = append(hosts[:activityHostLimit], fmt.Sprintf("(%d more)", more))
	}
	return hosts
}
