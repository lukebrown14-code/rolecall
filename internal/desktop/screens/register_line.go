package screens

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// What a list says today, in a sentence or two.

// line is the sentence, or nil for a place with nothing in it. It speaks of the whole place,
// whatever the list is narrowed to.
func (d *registerDrawing) line() []phrase {
	var all []tracker.Entry
	for _, e := range d.all {
		if e.On(d.reg.place, d.env.Now) {
			all = append(all, e)
		}
	}
	if len(all) == 0 {
		return nil
	}
	switch d.reg.place {
	case tracker.PlaceLeads:
		return d.leadsLine(all)
	case tracker.PlaceDismissed:
		return []phrase{words("You passed on these. Restore one and it goes back to be decided.")}
	case tracker.PlaceFiltered:
		return []phrase{words("Your own rules set these aside. Restore one if a rule got it wrong.")}
	case tracker.PlacePreparing:
		return d.preparingLine(all)
	case tracker.PlaceWaiting:
		return d.waitingLine(all)
	case tracker.PlaceTalking:
		return d.talkingLine(all)
	case tracker.PlaceClosed:
		return d.closedLine(all)
	}
	sent, open := 0, 0
	for _, e := range all {
		if _, _, ok := e.SentDay(d.env.Now.Location()); ok {
			sent++
		}
		if schedule.OpenStatus(e.App.Status) {
			open++
		}
	}
	out := "You have saved " + numbered(len(all)) + " and sent " + numbered(sent) + ". "
	switch open {
	case 0:
		return []phrase{words(out + "None is still open.")}
	case 1:
		return []phrase{words(out + "Of those saved, one is still open.")}
	}
	return []phrase{words(out + "Of those saved, " + numbered(open) + " are still open.")}
}

// numbered is a number inside a sentence: "none", "three" or "12".
func numbered(n int) string {
	if n == 0 {
		return toneNone
	}
	if n < len(numberWords) {
		return strings.ToLower(numberWords[n])
	}
	return strconv.Itoa(n)
}

func (d *registerDrawing) named(e tracker.Entry) phrase {
	id := d.app.id(e.App.Folder)
	return phrase{Text: name(id, e.App), Href: d.app.address(d.spec.screen, listState{view: d.state.view, app: id})}
}

// on is a day inside a sentence: "today", "tomorrow" or "on Mon 14 Dec".
func (d *registerDrawing) on(at time.Time) string {
	if days := schedule.DaysBetween(store.Today(d.env.Now), at); days == 0 || days == 1 {
		return d.away(at)
	}
	return "on " + withDay(at, d.env.Now)
}

func (d *registerDrawing) leadsLine(all []tracker.Entry) []phrase {
	var first *tracker.Entry
	var closes time.Time
	week := 0
	for i, e := range all {
		on, days, ok := schedule.DaysFrom(e.App.Closes, d.env.Now)
		if !ok || days < 0 || days > schedule.SoonDays {
			continue
		}
		week++
		if first == nil || on.Before(closes) {
			first, closes = &all[i], on
		}
	}
	switch week {
	case 0:
		return []phrase{words("None closes within a week.")}
	case 1:
		return []phrase{d.named(*first), words(" closes first, " + d.on(closes) + ". It is the only one closing within a week.")}
	}
	return []phrase{d.named(*first), words(" closes first, " + d.on(closes) + ". " + upperFirst(numbered(week)) + " close within a week.")}
}

func (d *registerDrawing) preparingLine(all []tracker.Entry) []phrase {
	var first *tracker.Entry
	var closes time.Time
	ready := 0
	for i, e := range all {
		gone := e.ClosedAd(d.env.Now)
		if e.App.Documents == store.DocsReady && !gone {
			ready++
		}
		if on, ok := store.LocalDay(e.App.Closes, d.env.Now.Location()); ok && !gone && (first == nil || on.Before(closes)) {
			first, closes = &all[i], on
		}
	}
	var out []phrase
	if first != nil {
		out = append(out, d.named(*first), words(" closes first, "+d.on(closes)+". "))
	}
	switch {
	case ready == 0:
		return append(out, words("None is ready to send yet."))
	case ready >= len(numberWords):
		return append(out, words("There are "+strconv.Itoa(ready)+" ready to send."))
	}
	return append(out, words(counted(ready, "is", "are")+" ready to send."))
}

func (d *registerDrawing) waitingLine(all []tracker.Entry) []phrase {
	longest := slices.MaxFunc(all, func(a, b tracker.Entry) int { return a.Silent(d.env.Now) - b.Silent(d.env.Now) })
	said := "No follow-up is due yet. "
	switch due := d.due(); {
	case !slices.ContainsFunc(all, func(e tracker.Entry) bool { return !e.Over }):
		said = "You accepted a job, so nothing here asks for a follow-up. "
	case d.env.FollowUpDays <= 0:
		said = ""
	case due >= len(numberWords):
		said = "You have " + strconv.Itoa(due) + " follow-ups due. "
	case due > 0:
		said = counted(due, "follow-up is", "follow-ups are") + " due. "
	}
	days := longest.Silent(d.env.Now)
	if days == 0 {
		return []phrase{words(strings.TrimSpace(said))}
	}
	return []phrase{words(said), d.named(longest), words(" has been silent longest, " + plural(days, "day", "days") + ".")}
}

func (d *registerDrawing) talkingLine(all []tracker.Entry) []phrase {
	var next, offer *tracker.Entry
	for i, e := range all {
		if e.Next != nil && !e.Next.Late && !e.Next.Due && (next == nil || e.Next.Day.Before(next.Next.Day) ||
			e.Next.Day.Equal(next.Next.Day) && orLast(e.Next.Time) < orLast(next.Next.Time)) {
			next = &all[i]
		}
		if e.App.Status == store.StatusOffer && !e.Over && (offer == nil || replyBy(e) < replyBy(*offer)) {
			offer = &all[i]
		}
	}
	out := []phrase{words("Nothing is booked.")}
	if next != nil {
		when := " is next, " + d.on(next.Next.Day)
		if next.Next.Time != "" {
			when += " at " + next.Next.Time
		}
		out = []phrase{d.named(*next), words(when + ".")}
	}
	if offer == nil || offer == next {
		return out
	}
	out = append(out, words(" "), d.named(*offer))
	on, days, ok := time.Time{}, 0, false
	if offer.App.NextStep != nil {
		on, days, ok = schedule.DaysFrom(offer.App.NextStep.Day(), d.env.Now)
	}
	switch {
	case !ok:
		return append(out, words(" made an offer, with no reply date."))
	case days < 0:
		return append(out, words(" needed your reply by "+withDay(on, d.env.Now)+"."))
	}
	return append(out, words(" needs your reply by "+withDay(on, d.env.Now)+"."))
}

// replyBy puts an offer with no reply date last.
func replyBy(e tracker.Entry) string {
	if e.App.NextStep == nil {
		return "9"
	}
	return e.App.NextStep.At
}

func (d *registerDrawing) closedLine(all []tracker.Entry) []phrase {
	loc := d.env.Now.Location()
	day := func(e tracker.Entry) time.Time { on, _ := e.StatusDay(loc); return on }
	last := slices.MaxFunc(all, func(a, b tracker.Entry) int { return day(a).Compare(day(b)) })
	met := 0
	for _, e := range all {
		if e.Spoke {
			met++
		}
	}
	var out []phrase
	if on := day(last); !on.IsZero() {
		out = []phrase{d.named(last), words(" was the last to close, on " + tracker.ShortDate(on, d.env.Now) + ". ")}
	}
	if met == 0 {
		return append(out, words("None of them reached an interview."))
	}
	return append(out, words("Of all of them, "+numbered(met)+" reached an interview."))
}
