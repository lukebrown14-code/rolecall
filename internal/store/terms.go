package store

// Statuses are the values of a status_log entry (SCHEMA.md), in pipeline order.
const (
	StatusLead         = "Lead"
	StatusShortlisted  = "Shortlisted"
	StatusAccepted     = "Accepted"
	StatusDraft        = "Draft"
	StatusApplied      = "Applied"
	StatusInterviewing = "Interviewing"
	StatusOffer        = "Offer"
	StatusRejected     = "Rejected"
	StatusWithdrawn    = "Withdrawn"
	StatusDismissed    = "Dismissed"
)

// Statuses lists every Status in pipeline order.
var Statuses = []string{StatusLead, StatusShortlisted, StatusDraft, StatusApplied, StatusInterviewing, StatusOffer, StatusAccepted, StatusRejected, StatusWithdrawn, StatusDismissed}

// ClosedStatus reports whether the status carries a close reason.
// A dismissed lead can be restored and has no close reason.
func ClosedStatus(status string) bool {
	return status == StatusRejected || status == StatusWithdrawn
}

// SentStatus reports whether reaching this status implies the application was sent.
func SentStatus(status string) bool {
	switch status {
	case StatusApplied, StatusInterviewing, StatusOffer, StatusAccepted:
		return true
	default:
		return ClosedStatus(status)
	}
}

// Documents states (SCHEMA.md → Documents state); "" means nothing written yet.
const (
	DocsWritten = "Written"
	DocsReady   = "Ready"
)

// Fit values, strongest first; "" means not assessed.
const (
	FitStrong   = "Strong"
	FitGood     = "Good"
	FitMarginal = "Marginal"
	FitPoor     = "Poor"
)

// Fits lists every Fit, strongest first.
var Fits = []string{FitStrong, FitGood, FitMarginal, FitPoor}

// Required meta.yml keys (SCHEMA.md).
const (
	keyStatusLog = "status_log"
	keyTitle     = "title"
	keyCompany   = "company"
	keyTrack     = "track"
)

// Optional meta.yml keys about the ad and the verdict on it (SCHEMA.md).
const (
	keyURL           = "url"
	keyAggregatorURL = "aggregator_url"
	keyCloses        = "closes"
	keyFit           = "fit"
)
