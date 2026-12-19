package mcp

import (
	"errors"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type assessmentOutput struct {
	FitLevel           string `json:"fit_level"`
	FitEvidence        string `json:"fit_evidence,omitempty"`
	TransferableSkills string `json:"transferable_skills,omitempty"`
	Gaps               string `json:"gaps,omitempty"`
	Uncertainty        string `json:"uncertainty,omitempty"`
	PredictedInterest  string `json:"predicted_interest"`
	InterestReasoning  string `json:"interest_reasoning,omitempty"`
	OwnerInterest      string `json:"owner_interest"`
	EffectiveInterest  string `json:"effective_interest"`
}

func assessmentOf(a store.Application) assessmentOutput {
	r := a.Assessment
	return assessmentOutput{
		FitLevel: a.FitLevel().String(), FitEvidence: r.FitEvidence,
		TransferableSkills: r.TransferableSkills, Gaps: r.Gaps, Uncertainty: r.Uncertainty,
		PredictedInterest: r.PredictedInterest.String(), InterestReasoning: r.InterestReasoning,
		OwnerInterest: a.OwnerInterest.String(), EffectiveInterest: a.EffectiveInterest().String(),
	}
}

type setAssessmentInput struct {
	ExpectedRevision   string       `json:"expected_revision" jsonschema:"current revision from get_application"`
	ID                 string       `json:"id" jsonschema:"the Application folder relative to jobs/"`
	Fit                store.Rating `json:"fit_level,omitempty" jsonschema:"High, Medium or Low. Omit when unassessed."`
	FitEvidence        string       `json:"fit_evidence,omitempty" jsonschema:"Profile evidence matching the job ad, required for rated Fit"`
	TransferableSkills string       `json:"transferable_skills,omitempty"`
	Gaps               string       `json:"gaps,omitempty"`
	Uncertainty        string       `json:"uncertainty,omitempty"`
	PredictedInterest  store.Rating `json:"predicted_interest,omitempty" jsonschema:"High, Medium or Low, judged independently of Fit. Omit when unassessed."`
	InterestReasoning  string       `json:"interest_reasoning,omitempty"`
}

func (w *writer) setAssessment(in setAssessmentInput) (assessmentOutput, error) {
	var out assessmentOutput
	if in.ExpectedRevision == "" {
		return out, &Error{Code: Invalid, Reason: "expected_revision from get_application is required"}
	}
	a, err := w.applicationAt(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	if !a.JDHasText {
		return out, &Error{Code: Refused, Reason: "save the job ad before assessing the role"}
	}
	if len(in.FitEvidence)+len(in.TransferableSkills)+len(in.Gaps)+len(in.Uncertainty)+len(in.InterestReasoning) > maxMarkdown {
		return out, &Error{Code: Invalid, Reason: "combined assessment text exceeds " + markdownLimit}
	}
	a.Assessment = store.RoleAssessment{
		Fit: in.Fit, PredictedInterest: in.PredictedInterest,
		FitEvidence: strings.TrimSpace(in.FitEvidence), TransferableSkills: strings.TrimSpace(in.TransferableSkills),
		Gaps: strings.TrimSpace(in.Gaps), Uncertainty: strings.TrimSpace(in.Uncertainty),
		InterestReasoning: strings.TrimSpace(in.InterestReasoning),
	}
	if err := w.store.SetRoleAssessment(a.Folder, a.Assessment); err != nil {
		if errors.Is(err, store.ErrInvalidAssessment) {
			return out, &Error{Code: Invalid, Reason: err.Error()}
		}
		return out, about(a.Folder, err)
	}
	return assessmentOf(a), nil
}
