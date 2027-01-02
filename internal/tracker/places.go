package tracker

import (
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Place is where an Application is listed. Its Status decides.
type Place string

// The places, in the order Search all lists them. Every Application is in just one.
const (
	PlaceLeads     Place = "Leads"
	PlacePreparing Place = "Preparing"
	PlaceWaiting   Place = "Waiting to hear"
	PlaceTalking   Place = "Interviews & offers"
	PlaceClosed    Place = "Closed"
	PlaceDismissed Place = "Dismissed"
	// PlaceFiltered holds the Dismissed Applications a Search rule removed.
	PlaceFiltered Place = "Filtered"
	// PlaceAll is all of the others together.
	PlaceAll Place = ""
)

// Places is every place but PlaceAll.
func Places() []Place {
	return []Place{PlaceLeads, PlacePreparing, PlaceWaiting, PlaceTalking, PlaceClosed, PlaceDismissed, PlaceFiltered}
}

// PlaceOf is the place an Application is listed in. One that cannot be read is among Leads.
func PlaceOf(a store.Application) Place {
	switch a.Status {
	case store.StatusShortlisted, store.StatusDraft:
		return PlacePreparing
	case store.StatusApplied:
		return PlaceWaiting
	case store.StatusInterviewing, store.StatusOffer, store.StatusAccepted:
		return PlaceTalking
	case store.StatusRejected, store.StatusWithdrawn:
		return PlaceClosed
	case store.StatusDismissed:
		if a.Filtered() {
			return PlaceFiltered
		}
		return PlaceDismissed
	}
	return PlaceLeads
}

// Unsent reports a place of Applications not yet sent.
func (p Place) Unsent() bool { return p == PlaceLeads || p == PlacePreparing }

// The names Stage gives a Status it words apart.
const (
	StageReady     = "Ready"
	StagePreparing = "Preparing"
	StageInterview = "Interview"
)

// Stage projects the current packet without changing the recorded Status history.
func Stage(a store.Application) string {
	switch {
	case a.Filtered():
		return string(PlaceFiltered)
	case a.Unsent() && a.Documents == store.DocsReady:
		return StageReady
	case store.ClosedStatus(a.Status):
		return string(PlaceClosed)
	case a.Status == store.StatusDraft:
		return StagePreparing
	case a.Status == store.StatusInterviewing:
		return StageInterview
	}
	return a.Status
}
