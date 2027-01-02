package screens

import (
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

type releaseNote struct {
	Tag, Date           string
	Security, Shortened bool
	Lines               []noteLine
}

func (n releaseNote) DisplayVersion() string { return strings.TrimPrefix(n.Tag, "v") }

var noteHeading = regexp.MustCompile(`^#{1,6} +`)
var noteInline = regexp.MustCompile("\x60([^\x60]+)\x60|\\*\\*([^*]+)\\*\\*|__([^_]+)__")

type noteLine struct {
	Kind, Text string
}

func makeReleaseNote(tag, body string, date time.Time, security bool) releaseNote {
	note := releaseNote{Tag: tag, Security: security}
	if !date.IsZero() {
		note.Date = date.UTC().Format("2 January 2006")
	}
	const maxNote = 16 << 10
	if len(body) > maxNote {
		end := maxNote
		for !utf8.RuneStart(body[end]) {
			end--
		}
		body = body[:end]
		note.Shortened = true
	}
	// Give the common Markdown headings and lists structure. Every value still
	// goes through html/template as text. URLs and image syntax stay literal.
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line == "**Security update**" || line == "**Draft**":
			continue
		case noteHeading.MatchString(line):
			note.Lines = append(note.Lines, noteLine{"heading", noteInline.ReplaceAllString(noteHeading.ReplaceAllString(line, ""), "$1$2$3")})
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ "):
			note.Lines = append(note.Lines, noteLine{"bullet", noteInline.ReplaceAllString(line[2:], "$1$2$3")})
		default:
			note.Lines = append(note.Lines, noteLine{"paragraph", noteInline.ReplaceAllString(line, "$1$2$3")})
		}
	}
	return note
}

type updateCard struct {
	Release releaseInfo
	Guide   updateGuide
	Backup  string // where Settings saves a backup
}

type cornerPopUp struct {
	Title, Message, Label, ActionLabel, ActionHref, ReturnFocus, Receipt string
}

const whatsNewPendingTTL = 5 * time.Second

func (a *app) updateCardRoutes(r router, t *template.Template) {
	r.get("/updates/card", func(w http.ResponseWriter, req *http.Request) {
		found := a.updateView().Available
		if found.Tag == "" || (req.FormValue("version") != "" && found.Tag != req.FormValue("version")) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		draw(w, t, "update-card", updateCard{
			Release: found, Guide: updateCommand(req.Context(), found.Tag), Backup: a.settingsHref(settingsView{Page: pageBackup}),
		})
	})
	r.post("/updates/pop-up", func(w http.ResponseWriter, req *http.Request) {
		found := a.updateView().Available
		if found.Tag == "" || found.Tag != req.FormValue("version") || a.machine == nil || a.machine.Path == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		receipt := a.updateNoticeReceipt(found)
		if configfile.UpdateNoticeClaimed(a.machine.Path, receipt) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		popup := cornerPopUp{
			Title: "Rolecall " + found.DisplayVersion() + " is ready", Message: "See what changes in the new version.",
			ActionLabel: "See what changes", ReturnFocus: "update-trigger",
		}
		if found.Security {
			popup.Label = "Security update"
			popup.Message = "This update fixes a security problem. Please update soon."
		}
		popup.Receipt = receipt
		draw(w, t, "update-pop-up", popup)
	})
	r.post("/updates/after-open", func(w http.ResponseWriter, req *http.Request) {
		if a.server == nil || a.server.updates == nil || a.machine == nil || a.machine.Path == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		current := a.server.updates.version
		if !stableReleaseVersion(current) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a.whatsNewMu.Lock()
		defer a.whatsNewMu.Unlock()
		now := a.clock()
		if a.whatsNewPending == current {
			if now.Sub(a.whatsNewPendingAt) < whatsNewPendingTTL {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			a.whatsNewPending = ""
		}
		show := false
		_, err := configfile.Edit(a.machine.Path, func(held map[string]any) (map[string]any, error) {
			previous, _ := held["last_opened_version"].(string)
			if stableReleaseVersion(previous) {
				show = shouldShowWhatsNew(previous, current)
				return nil, nil
			}
			first := a.workspace.FirstOpenBackup()
			if first.Backup != "" && !first.Seen && !first.Gone && shouldShowWhatsNew("v0.11.2", current) {
				show = true
				return nil, nil
			}
			return map[string]any{"last_opened_version": current}, nil
		})
		if err != nil || !show {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a.whatsNewPending = current
		a.whatsNewPendingAt = now
		popup := cornerPopUp{
			Title: "Rolecall was updated", Message: "See Settings → What's new for the release notes.",
			ActionLabel: "See what's new", ActionHref: a.settingsHref(settingsView{Page: pageWhatsNew}), ReturnFocus: "main",
			Receipt: "opened-" + strings.TrimPrefix(current, "v"),
		}
		draw(w, t, "update-pop-up", popup)
	})
	r.post("/updates/notice/claim", func(w http.ResponseWriter, req *http.Request) {
		if a.machine == nil || a.machine.Path == "" || a.server == nil || a.server.updates == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		receipt := req.FormValue("receipt")
		if strings.HasPrefix(receipt, "opened-") {
			current := a.server.updates.version
			if !stableReleaseVersion(current) || receipt != "opened-"+strings.TrimPrefix(current, "v") {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			a.whatsNewMu.Lock()
			defer a.whatsNewMu.Unlock()
			if a.whatsNewPending != current {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			show := false
			_, err := configfile.Edit(a.machine.Path, func(held map[string]any) (map[string]any, error) {
				previous, _ := held["last_opened_version"].(string)
				if stableReleaseVersion(previous) {
					show = shouldShowWhatsNew(previous, current)
				} else {
					first := a.workspace.FirstOpenBackup()
					show = first.Backup != "" && !first.Seen && !first.Gone && shouldShowWhatsNew("v0.11.2", current)
				}
				if show {
					return map[string]any{"last_opened_version": current}, nil
				}
				return nil, nil
			})
			if err != nil || !show {
				a.whatsNewPending = ""
				a.whatsNewPendingAt = time.Time{}
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if receipt != a.updateNoticeReceipt(a.updateView().Available) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !configfile.ClaimUpdateNotice(a.machine.Path, receipt) {
			if strings.HasPrefix(receipt, "opened-") {
				a.whatsNewPending = ""
				a.whatsNewPendingAt = time.Time{}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(receipt, "opened-") {
			a.whatsNewPending = ""
			a.whatsNewPendingAt = time.Time{}
		}
		w.WriteHeader(http.StatusOK)
	})
}

func stableReleaseVersion(version string) bool {
	parts := releaseVersion.FindStringSubmatch(version)
	return parts != nil && parts[4] == ""
}

func shouldShowWhatsNew(previous, current string) bool {
	if !stableReleaseVersion(previous) || !stableReleaseVersion(current) {
		return false
	}
	newer, err := newerRelease(current, previous)
	return err == nil && newer
}

func (a *app) updateNoticeReceipt(found releaseInfo) string {
	if found.Tag == "" {
		return ""
	}
	receipt := "available-" + strings.TrimPrefix(found.Tag, "v")
	if found.Security {
		now := time.Now()
		if a.server.cfg.now != nil {
			now = a.server.cfg.now()
		}
		receipt += "_" + now.Format(time.DateOnly)
	}
	return receipt
}
