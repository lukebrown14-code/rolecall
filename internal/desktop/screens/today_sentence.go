package screens

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The day in a sentence or two. It names companies first, and counts only when there are too
// many to name. A name opens the job; a count goes to its place on the page.

// phrase is a piece of a computed sentence. Href makes it a link, Strong a bold one.
type phrase struct {
	Text, Href string
	Strong     bool
}

func words(text string) phrase { return phrase{Text: text} }

// maxNamed is how many of a kind the sentence names before it counts them.
const maxNamed = 2

func (d todayDrawing) sentence(today tracker.Today) []phrase {
	now := d.env.Now
	day := store.Today(now)
	company := func(i tracker.Dated) phrase {
		id := d.app.id(i.App.Folder)
		return phrase{Text: name(id, i.App), Href: d.app.home(i.App).Href}
	}
	var timed, closing, other, late, offers []tracker.Dated
	var next *tracker.Dated
	booked, ahead := false, false
	for n, i := range today.Dated {
		if i.Kind == tracker.DatedReply && schedule.DaysBetween(day, i.Day) <= offerSoon {
			offers = append(offers, i)
		}
		if i.Day.Equal(day) {
			booked, ahead = true, ahead || !i.Passed(now)
		}
		switch {
		case i.Day.After(day):
			if next == nil {
				next = &today.Dated[n]
			}
		case i.Kind == tracker.DatedReply: // said as an offer
		case i.Day.Before(day):
			late = append(late, i)
		case i.Time != "":
			timed = append(timed, i)
		case i.Kind == tracker.DatedCloses || i.Kind == tracker.DatedExpiry:
			closing = append(closing, i)
		default:
			other = append(other, i)
		}
	}

	var bits [][]phrase
	if len(timed) > maxNamed {
		bits = append(bits, []phrase{{Text: counted(len(timed), "appointment", "appointments"), Href: "#" + partToday}, words(", the first at " + timed[0].Time)})
	} else if len(timed) > 0 {
		var each [][]phrase
		for _, i := range timed {
			verb := " at "
			switch {
			case i.Underway(now):
				verb = " started at "
			case i.Passed(now):
				verb = " was at "
			}
			each = append(each, []phrase{company(i), words(verb + i.Time)})
		}
		bits = append(bits, listed(each))
	}
	if n := len(closing); n > maxNamed {
		bits = append(bits, []phrase{{Text: counted(n, "ad", "ads"), Href: "#" + partToday}, words(" close today")})
	} else if n > 0 {
		var each [][]phrase
		for _, i := range closing {
			each = append(each, []phrase{company(i)})
		}
		verb := " closes today"
		if n > 1 {
			verb = " close today"
		}
		bits = append(bits, append(listed(each), words(verb)))
	}
	if n := len(other); n == 1 {
		bits = append(bits, []phrase{company(other[0]), words(": " + lowerFirst(other[0].Title))})
	} else if n > 1 {
		bits = append(bits, []phrase{{Text: counted(n, "other thing", "other things"), Href: "#" + partToday}, words(" due")})
	}

	var out []phrase
	nextUp := func() {
		if next == nil {
			return
		}
		when := ", " + lowerFirst(relative(next.Day.Format(time.DateOnly), now))
		if next.Time != "" {
			when += " at " + next.Time
		}
		out = append(out, words(" Next is "), company(*next), words(when+"."))
	}
	said := 1
	if n := len(today.Sent); n > 0 {
		won := d.app.id(today.Ending.Won.Folder)
		to := d.app.home(today.Ending.Won).Href
		verb := " are still open. "
		if n == 1 {
			verb = " is still open. "
		}
		out = append(out, words("You accepted "), phrase{Text: name(won, today.Ending.Won), Href: to}, words(". "),
			phrase{Text: counted(n, "other application", "other applications"), Href: to}, words(verb))
	}
	switch {
	case booked && !ahead:
		out = append(out, words("Nothing else is booked today."))
		nextUp()
	case len(bits) > 0:
		glue := ", and "
		if len(bits) > maxNamed {
			glue = "; "
		}
		for i, bit := range bits {
			if i > 0 {
				out = append(out, words(glue))
				bit[0].Text = lowerCount(bit[0])
			}
			out = append(out, bit...)
		}
		out = append(out, words("."))
	case !booked:
		out = append(out, words("Nothing is booked today."))
		nextUp()
	default:
		said = 0 // only an offer is due today, and it is said next
	}

	if len(offers) > 0 {
		by := offerBy(offers[0].Day, now)
		if said > 0 {
			out = append(out, words(" "))
		}
		if len(offers) > 1 {
			out = append(out, phrase{Text: counted(len(offers), "offer", "offers") + " need your reply, the first " + by + ".", Strong: true})
		} else {
			verb := " needs your reply "
			if offers[0].Day.Before(day) {
				verb = " needed your reply "
			}
			who := company(offers[0])
			who.Strong = true
			out = append(out, who, phrase{Text: verb + by + ".", Strong: true})
		}
		said++
	}
	switch n := len(late); {
	case n == 1 && late[0].Kind == tracker.DatedInterview:
		out = append(out, words(" You have not said how "), company(late[0]), words(" went."))
		said++
	case n == 1:
		out = append(out, words(" "), company(late[0]), words(" was due "+lowerFirst(relative(late[0].Day.Format(time.DateOnly), now))+"."))
		said++
	case n > 1:
		out = append(out, words(" "), phrase{Text: counted(n, "thing", "things"), Href: "#" + partLate}, words(" are late."))
		said++
	case len(today.Missed) > 0 && !booked:
		out = append(out, words(" "), phrase{Text: counted(len(today.Missed), "ad", "ads"), Href: "#" + partMissed}, words(" closed before you applied."))
		said++
	}
	// The follow-ups have their own list beside this, so they are said only on a quiet day.
	if n := len(today.FollowUps); n > 0 && said < 2 {
		verb := " are due."
		if n == 1 {
			verb = " is due."
		}
		out = append(out, words(" "), phrase{Text: counted(n, "follow-up", "follow-ups"), Href: "#" + partFollowUp}, words(verb))
	}
	return out
}

// offerBy is when an offer's answer is due.
func offerBy(at, now time.Time) string {
	switch days := schedule.DaysBetween(store.Today(now), at); {
	case days == 0:
		return "today"
	case days == 1:
		return "tomorrow"
	case days > 1 && days < 7:
		return "by " + at.Format("Monday")
	}
	return "by " + withDay(at, now)
}

// listed joins named things: "A", "A and B", "A, B and C".
func listed(each [][]phrase) []phrase {
	var out []phrase
	for i, one := range each {
		switch {
		case i == 0:
		case i == len(each)-1:
			out = append(out, words(" and "))
		default:
			out = append(out, words(", "))
		}
		out = append(out, one...)
	}
	return out
}

// numberWords are the numbers written out in a sentence.
var numberWords = [...]string{"No", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"}

// counted is "One ad", "Three ads" or "12 ads".
func counted(n int, one, many string) string {
	word := strconv.Itoa(n)
	if n >= 0 && n < len(numberWords) {
		word = numberWords[n]
	}
	if n == 1 {
		return word + " " + one
	}
	return word + " " + many
}

// lowerCount is a phrase that no longer starts its sentence: a count loses its capital, a
// company keeps its own.
func lowerCount(p phrase) string {
	if strings.HasPrefix(p.Href, "#") {
		return lowerFirst(p.Text)
	}
	return p.Text
}

func lowerFirst(s string) string { return mapFirst(s, unicode.ToLower) }
func upperFirst(s string) string { return mapFirst(s, unicode.ToUpper) }

func mapFirst(s string, to func(rune) rune) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(to(r)) + s[size:]
}

// withDay is a date with its weekday, "Mon 14 Dec", with the year when it is not this one.
func withDay(at, now time.Time) string { return at.Format("Mon ") + tracker.ShortDate(at, now) }
