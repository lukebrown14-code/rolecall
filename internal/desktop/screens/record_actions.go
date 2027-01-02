package screens

import (
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// What the head of a record offers: at most one solid button, for what the Application wants
// now, a quieter one or two, and the rest under More.

const (
	movePath    = "/move"
	rowRecord   = "record" // the part of a button's id a list gives to its row
	wordDismiss = "Dismiss"

	wordShortlist = "Shortlist"
	wordAddLead   = "Add a Lead"
	wordOpenAd    = "Open ad"
	wordApplied   = "Record as applied"
	wordHow       = "How did it go?"
	wordAddDate   = "Add a date"
	paramBrief    = "brief"
	paramEvent    = "event"
	paramFor      = "for"
	forReply      = "reply"
	forLater      = "later"
	nextEvent     = "next" // the booked next step, which has no event of its own
	idFirst       = "do-record"
	idSecond      = "also-record"
	idAd          = "open-ad"
	idChangeDate  = "date-record"
)

// dialog is a button that opens a dialog about this Application.
func (d recordDrawing) dialog(id, label, name, path string, more ...string) todayAction {
	return todayAction{ID: id, Label: label, Name: name, Get: d.app.dialogHref(path, d.id, more...)}
}

// eventRef names a dated thing in an address.
func eventRef(i tracker.Dated) string { return eventKey(i.Event) }

func (d recordDrawing) headActions() (actions, menu []todayAction) {
	r, who := d.r, d.who
	solid := func(x todayAction) todayAction { x.Primary = true; return x }
	moveTo := func(id, label, name, to string) todayAction {
		return d.dialog(id, label, name, movePath, fieldTo, to, fieldOpened, modeOnly)
	}
	ad := todayAction{ID: idAd, Label: wordOpenAd, Name: "Open the ad from " + who, Open: webAddress(r.URL)}
	adShown := ad.Open == ""
	showAd := func() {
		if !adShown {
			actions, adShown = append(actions, ad), true
		}
	}
	dismiss := d.dismiss(r, rowRecord)
	dismiss.Quiet = false
	applied := moveTo(idFirst, wordApplied, "Record "+who+" as applied", store.StatusApplied)
	follow := d.todayDrawing.followUp(tracker.FollowUp{App: r})
	followed := follow.Actions[0]
	followed.ID = idSecond
	_, due, _ := d.followUp()

	switch {
	case r.Status == store.StatusDismissed:
		if targets, _ := tracker.MoveTargets(r); len(targets) > 0 {
			actions = append(actions, d.move(r, targets[0], "Restore to "+leadsScreen.Name, "Restore "+who, idFirst, true))
		}
	case r.Status == store.StatusLead:
		actions = append(actions, d.move(r, store.StatusShortlisted, wordShortlist, wordShortlist+" "+who, idFirst, true), dismiss)
	case r.Unsent() && schedule.Passed(r, d.env.Rules, d.env.Now):
		date := d.changeDate(r, rowRecord, "Change date", string(tracker.KeyCloses))
		date.Quiet = false
		actions = append(actions, solid(dismiss), date)
	case r.Unsent():
		if tracker.Stage(r) == tracker.StageReady {
			applied.Primary = true
		}
		actions = append(actions, applied)
		showAd()
		if applied.Primary && d.app.hasHost() && len(r.PDFs) > 0 {
			actions = append(actions, todayAction{ID: "download-all-pdfs", Label: "Download the files", Name: "Download the files for " + who,
				Get: d.app.dialogHref(downloadAllPath, d.id), Write: true})
		}
		menu = append(menu, dismiss)
	case r.Status == store.StatusApplied:
		if gone := d.passed(); gone != nil {
			actions = append(actions, d.settle(*gone))
			due = false
		}
		if !d.chasedToday() {
			followed.Primary = due
			actions = append(actions, followed)
		}
		actions = append(actions, d.dialog("talk-record", "They want to talk", who+" want to talk", movePath, fieldTo, store.StatusInterviewing))
		menu = append(menu, follow.Menu[1:]...)
	case r.Status == store.StatusInterviewing:
		actions = d.talking(followed, due)
	case r.Status == store.StatusOffer:
		reply := d.reply()
		if reply == nil && !d.frozen {
			actions = append(actions, solid(d.dialog(idFirst, "Add reply date", "Add the date "+who+" want your reply", recordWhenPath, paramFor, forReply)))
		}
		answer := d.dialog("reply-record", "Record your reply", "Record your reply to "+who, movePath, fieldOpened, modeReply)
		answer.Primary = reply != nil
		actions = append(actions, answer)
		if d.compare != nil {
			d.compare.Quiet = true
			actions = append(actions, *d.compare)
		}
		if reply != nil && !d.frozen {
			menu = append(menu, d.dialog("redate-record", "Change the reply date…", "Change the reply date for "+who, recordWhenPath, paramFor, forReply))
		}
	case r.Status == store.StatusAccepted && len(d.left.Sent)+len(d.left.Unsent) > 0:
		actions = append(actions, todayAction{ID: idFirst, Label: wordCloseSearch, Name: wordCloseSearch, Get: d.app.path(closeSearchPath), Primary: true})
	}
	if r.Status == store.StatusApplied || r.Status == store.StatusInterviewing || r.Status == store.StatusOffer {
		menu = append(menu, moveTo("no-record", "They said no…", who+" said no", store.StatusRejected))
	}
	// The record shows its dates, and the button that adds one, once it has some.
	if dates := d.dates(); dates.Add != nil && !dates.Show {
		add := *dates.Add
		add.Label += "…"
		menu = append(menu, add)
	}
	menu = append(menu, d.dialog("record-move", "Change Status…", "Change the Status of "+who, movePath))
	if !adShown {
		menu = append(menu, ad)
	}
	if ad.Open != "" {
		menu = append(menu, todayAction{ID: "copy-ad", Label: "Copy the ad’s link", Name: "Copy the link to the ad from " + who, Copy: ad.Open})
	}
	return actions, menu
}

// talking is what an Application at Interviewing offers.
func (d recordDrawing) talking(followed todayAction, due bool) []todayAction {
	if d.frozen {
		return nil
	}
	if gone := d.passed(); gone != nil {
		return []todayAction{d.settle(*gone)}
	}
	if next := d.next(); next != nil {
		if next.Kind != tracker.DatedInterview && next.Kind != tracker.DatedAssessment {
			return []todayAction{d.reschedule(*next, idFirst)}
		}
		out := []todayAction{{ID: idFirst, Label: wordBriefing, Name: "Briefing for " + d.who, Href: d.briefHref(eventRef(*next)), Primary: true}}
		if next.Underway(d.env.Now) {
			how := d.outcome(*next, idSecond)
			how.Quiet = true
			out = append(out, how)
		}
		return out
	}
	add := d.dialog(idFirst, wordAddDate, "Add a date for "+d.who, recordEventPath)
	add.Primary = !due
	out := []todayAction{add}
	if due && !d.chasedToday() {
		followed.Primary = true
		out = append([]todayAction{followed}, out...)
	}
	return out
}

// settle records what became of something whose time has passed.
func (d recordDrawing) settle(gone tracker.Dated) todayAction {
	if gone.Kind == tracker.DatedInterview {
		how := d.outcome(gone, idFirst)
		how.Primary = true
		return how
	}
	word := "done"
	if gone.Kind == tracker.DatedAssessment {
		word = "sent"
	}
	return todayAction{ID: idFirst, Label: "Mark as " + word, Name: "Mark " + strings.TrimRight(gone.Title, ".") + " for " + d.who + " as " + word, Primary: true,
		Post: d.app.path(eventOutcomePath), Fields: []hiddenField{{Name: fieldApp, Value: d.id}, {Name: paramEvent, Value: eventRef(gone)},
			{Name: fieldRevision, Value: revisionOf(gone.Event)}, {Name: fieldOutcome, Value: upperFirst(word) + " " + tracker.ShortDate(d.today(), d.env.Now) + "."}}}
}

// howName is that question with the company in it, for a screen reader.
func howName(company string) string { return "How did it go with " + company + "?" }

func (d recordDrawing) outcome(i tracker.Dated, id string) todayAction {
	return d.dialog(id, wordHow, howName(d.who), eventOutcomePath, paramEvent, eventRef(i))
}

func (d recordDrawing) reschedule(i tracker.Dated, id string) todayAction {
	return d.dialog(id, "Reschedule", "Reschedule "+strings.TrimRight(i.Title, ".")+" with "+d.who, eventWhenPath, paramEvent, eventRef(i))
}

// briefHref is the briefing for a dated thing, on the address of the record.
func (d recordDrawing) briefHref(ref string) string {
	d.state.brief = ref
	return d.app.address(d.spec.screen, d.state)
}
