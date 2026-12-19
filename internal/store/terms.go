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
