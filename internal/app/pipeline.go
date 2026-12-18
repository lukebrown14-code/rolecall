package app

import (
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Stage projects the current packet without changing the recorded Status history.
func Stage(a store.Application) string {
	if a.Filtered() {
		return "Filtered"
	}
	if a.Unsent() && a.Documents == store.DocsReady {
		return "Ready"
	}
	switch a.Status {
	case store.StatusDraft:
		return "Preparing"
	case store.StatusInterviewing:
		return "Interview"
	case store.StatusRejected, store.StatusWithdrawn:
		return "Closed"
	}
	return a.Status
}

// Pipeline views are independent of the sent-only grouping used by Search all.
const (
	ViewCombined          View = "Active"
	ViewIncludingInactive View = "Include inactive"
	ViewLead              View = "Lead"
	ViewShortlisted       View = store.StatusShortlisted
	ViewPreparing         View = "Preparing"
	ViewReady             View = "Ready"
	ViewAccepted          View = store.StatusAccepted
)

// PipelineFields holds the comparable values shared by rows and their filters.
type PipelineFields struct {
	Fit, Interest, Salary, Arrangement, Deadline, Source string
}

func FieldsForPipeline(a store.Application) PipelineFields {
	pay := "Unknown"
	if a.PayMin != nil {
		pay = "Known"
	}
	return PipelineFields{Fit: a.FitLevel().String(), Interest: a.EffectiveInterest().String(), Salary: pay, Arrangement: a.WorkArrangement, Deadline: a.Closes, Source: a.Source}
}

// Matches uses the Workspace exchange rates for annual salary floors.
func (f PipelineFields) Matches(a store.Application, fx map[string]float64) bool {
	v := FieldsForPipeline(a)
	if f.Salary != "" && f.Salary != v.Salary {
		floor, err := strconv.ParseFloat(f.Salary, 64)
		pay := store.EstimatePay(a.AdFacts, fx)
		if err != nil || !pay.OK || !(pay.MinAUD >= floor) {
			return false
		}
	}
	return (f.Fit == "" || f.Fit == v.Fit) &&
		(f.Interest == "" || f.Interest == v.Interest) &&
		(f.Arrangement == "" || f.Arrangement == v.Arrangement) &&
		(f.Deadline == "" || f.Deadline == v.Deadline) &&
		(f.Source == "" || f.Source == v.Source)
}
