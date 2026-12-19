package mcp

import (
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"strings"
	"time"
)

type discoveryInput struct {
	OneOff     *store.DiscoveryThresholds `json:"one_off,omitempty" jsonschema:"Replace thresholds for this candidate only on explicit Owner request"`
	Ad         captureLeadInput           `json:"ad"`
	Assessment store.RoleAssessment       `json:"assessment"`
}
type discoveryResult struct {
	Decision string `json:"decision"`
	ID       string `json:"id,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

func (w *writer) discoverLead(in discoveryInput) (discoveryResult, error) {
	ad := in.Ad
	var out discoveryResult
	keys, err := w.captureFields(ad)
	if err != nil {
		return out, err
	}
	same, why, err := w.savedAlready(keys, ad.JDMarkdown)
	if err != nil {
		return out, err
	}
	if same != "" {
		return discoveryResult{Decision: "duplicate", ID: applicationID(w.store.Root(), same), Reason: why}, nil
	}
	now := time.Now()
	findings, err := w.store.CheckCapture(sweep.CompileBlockers, keys, ad.JDMarkdown, now)
	if err != nil {
		return out, err
	}
	for _, f := range findings {
		if f.Certain {
			return discoveryResult{Decision: "excluded", Reason: f.Reason + " " + f.Note}, nil
		}
	}
	if len(findings) > 0 {
		return discoveryResult{Decision: "review", Reason: findings[0].Note}, nil
	}
	a := in.Assessment
	prefs, err := w.store.SearchPreferences(ad.Track)
	if err != nil {
		return out, preferenceError(err)
	}
	limits := prefs.Effective.Thresholds
	if in.OneOff != nil {
		limits = in.OneOff
	}
	reason, err := limits.BelowMinimum(a)
	if err != nil {
		return out, &Error{Code: Invalid, Reason: err.Error()}
	}
	if reason != "" {
		return discoveryResult{Decision: "skipped", Reason: reason}, nil
	}
	if len(a.FitEvidence)+len(a.TransferableSkills)+len(a.Gaps)+len(a.Uncertainty)+len(a.InterestReasoning) > maxMarkdown || strings.TrimSpace(ad.JDMarkdown) == "" {
		return out, &Error{Code: Invalid, Reason: "Provide ad text and keep assessment within " + markdownLimit}
	}
	keys[keyAddedBy] = "agent"
	folder, err := w.store.CaptureAssessed(keys, ad.JDMarkdown, now, a)
	if err != nil {
		return out, about(w.store.Root(), err)
	}
	return discoveryResult{Decision: "saved", ID: applicationID(w.store.Root(), folder)}, nil
}
