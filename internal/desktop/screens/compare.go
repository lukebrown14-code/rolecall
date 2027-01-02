package screens

import (
	"cmp"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// Compare puts the jobs still being talked about side by side: the same questions of each, one
// scale of pay, and a line where an offer needs its reply. What is right of it comes too late.

const (
	comparePath = "/compare"

	paramShow   = "show"   // an Application to compare, once for each
	paramChosen = "chosen" // the Owner has chosen which, even if none

	compareLines = 6 // of the ad, the gaps and the notes
)

type comparePage struct {
	URL, Path, Back string
	Choices         []compareChoice
	Showing         string
	Empty           *emptyState
	Groups          []compareGroup
	Columns         []compareColumn
	Scale           string // what the pay scale runs between
}

type compareChoice struct {
	ID, Label string
	On        bool
}

// compareGroup heads the columns on one side of the reply. Late is the first after it.
type compareGroup struct {
	Title string
	Span  int
	Late  bool
}

// compareColumn is one Application.
type compareColumn struct {
	Href, Company, Title string
	Late                 bool // the line of the reply is on its left
	Status, Stage        string
	Next                 registerCell
	When, What           string
	Reply                *todayAction
	Pay                  comparePay
	Where, Arrangement   string
	Fit                  string
	Interest             registerCell
	Offers, Gaps, Notes  []string
}

type comparePay struct {
	Figure   string
	Said     string // the ad's, under an offer
	Scale    *payScale
	Against  string // how it stands beside the offer
	Found    *todayAction
	Unscaled bool
}

// payScale is pay on the one scale, out of hushWidth. Offer is where the offer is, -1 for none.
type payScale struct{ From, Width, Offer int }

func (a *app) compareRoutes(r router) {
	page := a.parse("templates/compare.html", "templates/empty.html", "templates/lists/*.html", "templates/record/icons.html", "templates/today/*.html")
	r.get(comparePath, func(w http.ResponseWriter, q *http.Request) {
		apps, err := a.applications(q.Header.Get("HX-Request") == "")
		if err != nil {
			http.Error(w, "rolecall cannot read the jobs folder in this Workspace.", http.StatusInternalServerError)
			return
		}
		a.render(w, page, talkingScreen, a.compare(q.URL.Query(), apps))
	})
}

// live reports an Application that can be compared.
func live(r store.Application) bool {
	return r.Malformed == nil && (r.Status == store.StatusOffer || r.Status == store.StatusInterviewing)
}

// dated reports something booked or promised. A follow-up that is due has no day of its own.
func dated(e tracker.Entry) bool { return e.Next != nil && !e.Next.Due }

// compareLink offers the page once there are two to put beside each other.
func (a *app) compareLink(apps []store.Application) *todayAction {
	n := 0
	for _, r := range apps {
		if live(r) {
			n++
		}
	}
	if n < pair {
		return nil
	}
	return &todayAction{ID: "compare", Label: "Compare side by side", Name: "Compare the " + strconv.Itoa(n) + " side by side", Href: a.path(comparePath)}
}

func (a *app) compare(q url.Values, apps []store.Application) comparePage {
	env, ws := a.env()
	d := registerDrawing{todayDrawing: todayDrawing{app: a, env: env, ws: ws}, spec: talkingList, notes: map[string]string{}}
	p := comparePage{Path: a.path(comparePath), Back: a.href(talkingScreen)}
	all := slices.DeleteFunc(tracker.Entries(apps, a.workEvents(), env), func(e tracker.Entry) bool { return !live(e.App) })
	// In the order they happen, so that what comes after the reply is on its right.
	at := func(e tracker.Entry) string {
		if !dated(e) {
			return "~"
		}
		return e.Next.Day.Format(time.DateOnly) + orLast(e.Next.Time)
	}
	slices.SortStableFunc(all, func(x, y tracker.Entry) int {
		return cmp.Or(cmp.Compare(at(x), at(y)), cmp.Compare(x.App.CompanyLabel(), y.App.CompanyLabel()))
	})
	if len(all) == 0 {
		p.Empty = &emptyState{Heading: "Nothing live to compare", Text: "Offers and interviews appear side by side here.",
			Primary: &emptyAction{Label: allScreen.Name, Href: a.path(allScreen.Path)}}
		return p
	}
	var list []tracker.Entry
	kept := url.Values{}
	for _, e := range all {
		id := a.id(e.App.Folder)
		on := q.Get(paramChosen) == "" || slices.Contains(q[paramShow], id)
		p.Choices = append(p.Choices, compareChoice{ID: id, Label: name(id, e.App), On: on})
		if on {
			list = append(list, e)
			kept.Add(paramShow, id)
		}
	}
	p.URL = p.Path
	if len(list) < len(all) {
		kept.Set(paramChosen, "1")
		p.URL += "?" + kept.Encode()
	}
	p.Showing = "Showing " + strconv.Itoa(len(list)) + " of " + strconv.Itoa(len(all))
	if len(list) == 0 {
		p.Empty = &emptyState{Heading: "Nothing chosen", Text: "Choose at least one from the list above."}
		return p
	}
	late := d.replyLine(&p, list)
	scale := scaleOf(list)
	p.Scale = scale.words()
	for i, e := range list {
		p.Columns = append(p.Columns, d.compareColumn(e, scale))
		p.Columns[i].Late = i == late
	}
	return p
}

// replyLine heads the columns by what the Owner will know before an offer needs its reply, and is
// the first column after it, -1 for none. The list is in order of date.
func (d *registerDrawing) replyLine(p *comparePage, list []tracker.Entry) int {
	var offer *tracker.Entry
	var day time.Time
	for i, e := range list {
		if e.App.Status != store.StatusOffer || offer != nil {
			continue
		}
		for _, on := range tracker.DatedFor(e.App, e.Events, d.env) {
			if on.Kind == tracker.DatedReply && !on.Passed(d.env.Now) {
				offer, day = &list[i], on.Day
			}
		}
	}
	if offer == nil {
		return -1
	}
	by, after := 0, 0
	for _, e := range list {
		switch {
		case e.App.Folder == offer.App.Folder || dated(e) && !e.Next.Day.After(day):
			by++
		case dated(e):
			after++
		}
	}
	none := len(list) - by - after
	p.Groups = []compareGroup{{Title: "Before " + name(d.app.id(offer.App.Folder), offer.App) + " needs your reply, " + withDay(day, d.env.Now), Span: by}}
	if after > 0 {
		p.Groups = append(p.Groups, compareGroup{Title: "After your reply", Span: after, Late: true})
	}
	if none > 0 {
		p.Groups = append(p.Groups, compareGroup{Title: noDate, Span: none, Late: after == 0})
	}
	if by == len(list) {
		return -1
	}
	return by
}

func (d *registerDrawing) compareColumn(e tracker.Entry, scale moneyScale) compareColumn {
	r, id := e.App, d.app.id(e.App.Folder)
	c := compareColumn{Href: d.app.home(r).Href, Company: name(id, r), Title: r.Title, Status: r.Status, Stage: stageClass(r.Status),
		Next: d.nextCell(e, false), Where: cmp.Or(r.Location, notStated), Arrangement: upperFirst(r.WorkArrangement), Fit: string(r.FitLevel()),
		Interest: registerCell{Kind: cellInterest, Interest: d.app.interest(r), App: id, Company: name(id, r)}}
	if e.Next != nil {
		c.What, c.When = e.Next.What, c.Next.Top
		if e.Next.Time != "" && !e.Next.Late {
			c.When += ", " + e.Next.Time
		}
		if r.Status == store.StatusOffer && !e.Next.Late {
			c.Reply = &todayAction{ID: "reply-" + id, Label: "Record your reply", Name: "Record your reply to " + c.Company, Get: d.app.dialogHref(movePath, id, fieldOpened, modeReply)}
		}
	}
	c.Pay = scale.pay(r, offerPay(r))
	if figure := d.app.offerInNote(r); figure != "" {
		c.Pay.Found = d.app.recordOffer(id, figure, "use-offer-"+id)
	}
	ad, _ := d.app.readingText(r.Folder, fileJD)
	c.Offers = adOffers(string(ad))
	c.Gaps = points(r.Assessment.Gaps, compareLines)
	if len(c.Gaps) == 0 && r.GapsHasText {
		text, _ := d.app.readingText(r.Folder, fileGaps)
		c.Gaps = points(string(untitled(text)), compareLines)
	}
	if len(c.Gaps) == 0 {
		for _, gap := range d.app.workspace.GapsOf(r) {
			c.Gaps = append(c.Gaps, upperFirst(gap))
		}
	}
	c.Notes = points(d.notesOf(e), compareLines)
	return c
}

var offersHeading = regexp.MustCompile(`(?i)^#+\s*(?:what we offer|what you(?:’|')ll get|what(?:’|')s on offer|benefits|perks|the offer|why join)\b`)

// adOffers is what an ad says it gives, from the part of it that lists that.
func adOffers(ad string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(ad, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			in = offersHeading.MatchString(line)
			continue
		}
		if in && line != "" && len(out) < compareLines {
			out = append(out, plainLine(line))
		}
	}
	return out
}

// moneyScale is the one range every yearly figure is drawn on, in one currency.
type moneyScale struct {
	from, to float64
	currency string
	offer    float64 // 0 for none
}

const (
	payRoom = 8000  // kept clear at each end
	payStep = 10000 // what the ends are rounded to
)

func currencyOf(r store.Application) string { return cmp.Or(r.Currency, "AUD") }

// yearly is an Application's pay when it is a figure for a year.
func yearly(r store.Application) (low, high float64, ok bool) {
	if r.PayMin == nil || r.PayUnit != store.PayYear && r.PayUnit != "" {
		return 0, 0, false
	}
	low, high = *r.PayMin, *r.PayMin
	if r.PayMax != nil {
		high = max(low, *r.PayMax)
	}
	return low, high, true
}

func yearlyOffer(r store.Application) (float64, bool) {
	if r.OfferPay == nil || r.PayUnit != store.PayYear && r.PayUnit != "" {
		return 0, false
	}
	return *r.OfferPay, true
}

// scaleOf runs from the least to the most of those paid in the first one's currency.
func scaleOf(list []tracker.Entry) moneyScale {
	var s moneyScale
	add := func(r store.Application, low, high float64) {
		if s.currency == "" {
			s.currency, s.from, s.to = currencyOf(r), low, high
		}
		if currencyOf(r) == s.currency {
			s.from, s.to = min(s.from, low), max(s.to, high)
		}
	}
	for _, e := range list {
		if offer, ok := yearlyOffer(e.App); ok {
			add(e.App, offer, offer)
			if s.offer == 0 && currencyOf(e.App) == s.currency {
				s.offer = offer
			}
		}
	}
	for _, e := range list {
		if low, high, ok := yearly(e.App); ok {
			add(e.App, low, high)
		}
	}
	if s.currency != "" {
		s.from = max(0, math.Floor((s.from-payRoom)/payStep)*payStep)
		s.to = math.Ceil((s.to+payRoom)/payStep) * payStep
	}
	return s
}

func (s moneyScale) words() string {
	if s.currency == "" {
		return ""
	}
	return tracker.BriefPay(store.AdFacts{PayMin: &s.from, PayMax: &s.to, Currency: s.currency})
}

func (s moneyScale) at(v float64) int {
	return int(math.Round(hushWidth * (v - s.from) / (s.to - s.from)))
}

func (s moneyScale) pay(r store.Application, offer string) comparePay {
	said := tracker.BriefPay(r.AdFacts)
	p := comparePay{Figure: cmp.Or(offer, said)}
	if offer != "" {
		p.Said = "Offered. The ad did not say."
		if said != "" {
			p.Said = "Offered. The ad said " + said + "."
		}
	}
	low, high, ok := yearly(r)
	if given, has := yearlyOffer(r); !ok && has {
		low, high, ok = given, given, true
	}
	switch {
	case !ok || currencyOf(r) != s.currency:
		p.Unscaled = p.Figure != ""
		return p
	case high < payRoom:
		p.Unscaled = true // an hourly figure entered as a year's
		return p
	}
	const least = 15 // a single figure still shows as a mark
	p.Scale = &payScale{From: s.at(low), Width: max(least, s.at(high)-s.at(low)), Offer: -1}
	if s.offer == 0 {
		return p
	}
	p.Scale.Offer = s.at(s.offer)
	if offer != "" {
		return p
	}
	switch {
	case low > s.offer:
		p.Against = "All above the offer"
	case high < s.offer:
		p.Against = "All below the offer"
	case store.RoundThousands(high-s.offer) > 0:
		over := high - s.offer
		p.Against = "Tops out " + tracker.BriefPay(store.AdFacts{PayMin: &over, Currency: s.currency}) + " above the offer"
	default:
		p.Against = "Tops out at the offer"
	}
	return p
}

func appsOf(entries []tracker.Entry) []store.Application {
	out := make([]store.Application, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.App)
	}
	return out
}
