package store

import (
	"errors"
	"os"
	"strings"
)

// Rating is a Fit or Interest level. A zero value represents an unassessed role.
type Rating string

const (
	RatingHigh   Rating = "High"
	RatingMedium Rating = "Medium"
	RatingLow    Rating = "Low"
)

func (r Rating) String() string {
	if r == "" {
		return "Unassessed"
	}
	return string(r)
}

// FitLevel projects the current Fit, including legacy verdicts.
func (a Application) FitLevel() Rating {
	if a.Assessment.Fit != "" {
		return a.Assessment.Fit
	}
	switch a.Fit {
	case FitStrong:
		return RatingHigh
	case FitGood:
		return RatingMedium
	case FitMarginal, FitPoor:
		return RatingLow
	default:
		return ""
	}
}

// RoleAssessment records the evidence for Fit and the independently predicted Interest.
type RoleAssessment struct {
	Fit                Rating `json:"fit_level,omitempty"`
	PredictedInterest  Rating `json:"predicted_interest,omitempty"`
	FitEvidence        string `json:"fit_evidence,omitempty"`
	TransferableSkills string `json:"transferable_skills,omitempty"`
	Gaps               string `json:"gaps,omitempty"`
	Uncertainty        string `json:"uncertainty,omitempty"`
	InterestReasoning  string `json:"interest_reasoning,omitempty"`
}

func (a RoleAssessment) valid() bool {
	return a.Fit.valid() && a.PredictedInterest.valid() && (a.Fit == "" || strings.TrimSpace(a.FitEvidence) != "")
}

func (r Rating) valid() bool {
	return r == "" || r == RatingHigh || r == RatingMedium || r == RatingLow
}

// EffectiveInterest prefers the Owner rating when one has been set.
func (a Application) EffectiveInterest() Rating {
	if a.OwnerInterest != "" {
		return a.OwnerInterest
	}
	return a.Assessment.PredictedInterest
}

const assessmentSchema = `
CREATE TABLE IF NOT EXISTS application_assessments (
 application_id INTEGER PRIMARY KEY REFERENCES applications(id),
 fit_level TEXT NOT NULL DEFAULT '' CHECK(fit_level IN ('','High','Medium','Low')),
 fit_evidence TEXT NOT NULL DEFAULT '',
 transferable_skills TEXT NOT NULL DEFAULT '',
 gaps TEXT NOT NULL DEFAULT '',
 uncertainty TEXT NOT NULL DEFAULT '',
 predicted_interest TEXT NOT NULL DEFAULT '' CHECK(predicted_interest IN ('','High','Medium','Low')),
 interest_reasoning TEXT NOT NULL DEFAULT '',
 owner_interest TEXT NOT NULL DEFAULT '' CHECK(owner_interest IN ('','High','Medium','Low')),
 CHECK(fit_level = '' OR trim(fit_evidence) <> '')
) STRICT;
`

var (
	ErrInvalidAssessment = errors.New("use High, Medium, Low or blank for each rating, and provide evidence for a rated Fit")
	ErrInvalidInterest   = errors.New("choose High, Medium, Low or Use prediction")
	ErrInterestChanged   = errors.New("Owner Interest changed. Review the current rating and try again.")
)

// SupportsAssessments reports whether this Store can save structured assessments.
func (s *Store) SupportsAssessments() bool { return s.applications != nil }

// SetRoleAssessment replaces the Agent's assessment while preserving Owner Interest.
func (s *Store) SetRoleAssessment(folder string, assessment RoleAssessment) error {
	if !assessment.valid() {
		return ErrInvalidAssessment
	}
	return s.exclusively(func(s *Store) error {
		return s.writeAssessment(folder, `
INSERT INTO application_assessments(application_id,fit_level,fit_evidence,transferable_skills,gaps,uncertainty,predicted_interest,interest_reasoning)
SELECT id,?,?,?,?,?,?,? FROM applications WHERE folder=?
ON CONFLICT(application_id) DO UPDATE SET fit_level=excluded.fit_level, fit_evidence=excluded.fit_evidence,
 transferable_skills=excluded.transferable_skills, gaps=excluded.gaps, uncertainty=excluded.uncertainty,
 predicted_interest=excluded.predicted_interest, interest_reasoning=excluded.interest_reasoning`,
			assessment.Fit, assessment.FitEvidence, assessment.TransferableSkills, assessment.Gaps,
			assessment.Uncertainty, assessment.PredictedInterest, assessment.InterestReasoning, s.relativePath(folder))
	})
}

// SetOwnerInterest changes only the Owner's rating. Blank returns to the prediction.
func (s *Store) SetOwnerInterest(folder string, rating, expected Rating) error {
	if !rating.valid() {
		return ErrInvalidInterest
	}
	return s.exclusively(func(s *Store) error {
		if !s.SupportsAssessments() {
			return errors.New("assessments require a migrated Workspace")
		}
		record, err := s.applicationRow(folder)
		if err != nil {
			return err
		}
		if record.app.OwnerInterest != expected && record.app.OwnerInterest != rating {
			return ErrInterestChanged
		}
		return s.writeAssessment(folder, `
INSERT INTO application_assessments(application_id,owner_interest)
SELECT id,? FROM applications WHERE folder=?
ON CONFLICT(application_id) DO UPDATE SET owner_interest=excluded.owner_interest`, rating, s.relativePath(folder))
	})
}

func (s *Store) writeAssessment(folder, query string, args ...any) error {
	if !s.SupportsAssessments() {
		return errors.New("assessments require a migrated Workspace")
	}
	if err := s.applicationRecord(folder); err != nil {
		return err
	}
	tx, err := s.applications.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(query, args...)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return os.ErrNotExist
	}
	if _, err := tx.Exec("UPDATE applications SET revision=revision+1 WHERE folder=?", s.relativePath(folder)); err != nil {
		return err
	}
	return tx.Commit()
}
