package app

import "github.com/lukebrown14-code/rolecall/internal/store"

// Screen is a screen that lists Applications.
type Screen string

// The list screens. Stats, Profile and Settings list none.
const (
	Leads    Screen = "Leads"
	Drafts   Screen = "Drafts"
	Pipeline Screen = "Pipeline"
)

// View is one view of a list screen. Applied, Interviewing and Offer are named after
// their one Status.
type View string

// The views, in the order their screen shows them.
const (
	ViewLeads     View = "Leads"
	ViewDismissed View = "Dismissed"
	// ViewFiltered holds the Dismissed Applications a Search rule removed.
	ViewFiltered View = "Filtered"
	ViewDrafts   View = "Drafts"
	// ViewDeadlines lists every Lead and Draft with a close date, or one the ad left
	// unclear, soonest first.
	ViewDeadlines View = "Deadlines"
	// ViewAll is every Application past Draft, one section per Pipeline view.
	ViewAll          View = "All"
	ViewApplied      View = store.StatusApplied
	ViewInterviewing View = store.StatusInterviewing
	ViewOffer        View = store.StatusOffer
	ViewClosed       View = "Closed"
	// ViewFollowUps lists Pipeline's Follow-ups due, most overdue first. It is not among
	// Views: the Lite TUI marks them in their rows, so only a front end that offers it
	// asks for it, and no Application's Location is it.
	ViewFollowUps View = "Follow-up due"
)

// Screens is the list screens in key order.
func Screens() []Screen { return []Screen{Leads, Drafts, Pipeline} }

// Views is a screen's views in order, or nil for a screen that lists no Applications.
func Views(s Screen) []View {
	switch s {
	case Leads:
		return []View{ViewLeads, ViewDismissed, ViewFiltered}
	case Drafts:
		return []View{ViewDrafts, ViewDeadlines}
	case Pipeline:
		return append([]View{ViewCombined, ViewIncludingInactive, ViewLead, ViewShortlisted, ViewPreparing, ViewReady, ViewAll}, Parts(ViewAll)...)
	}
	return nil
}

// Parts is the views a combined view is made of, in the order it lists them, or nil for
// a view of its own.
func Parts(v View) []View {
	if v == ViewAll {
		return []View{ViewApplied, ViewInterviewing, ViewOffer, ViewAccepted, ViewClosed}
	}
	return nil
}

// Location is the screen and view an Application is listed in: its Status's, except that
// one a Search rule dismissed is Filtered rather than Dismissed.
func Location(a store.Application) (Screen, View) {
	if a.Filtered() {
		return Leads, ViewFiltered
	}
	return StatusLocation(a.Status)
}

// StatusLocation maps an Application Status to its screen and view.
func StatusLocation(status string) (Screen, View) {
	switch status {
	case store.StatusDismissed:
		return Leads, ViewDismissed
	case store.StatusDraft:
		return Drafts, ViewDrafts
	case store.StatusApplied, store.StatusInterviewing, store.StatusOffer, store.StatusAccepted:
		return Pipeline, View(status)
	case store.StatusRejected, store.StatusWithdrawn:
		return Pipeline, ViewClosed
	default: // Lead, and anything unreadable
		return Leads, ViewLeads
	}
}

// BeforeApplied reports whether a view holds Applications not yet sent: Leads and Drafts.
func BeforeApplied(v View) bool { return v == ViewLeads || v == ViewDrafts }
