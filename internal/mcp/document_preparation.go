package mcp

import (
	"context"
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type documentPreparationOutput struct {
	Revision               string                 `json:"revision" jsonschema:"Application revision for expected_revision when saving"`
	Track                  string                 `json:"track"`
	Positioning            store.TrackPositioning `json:"positioning"`
	JobAd                  string                 `json:"job_ad"`
	CoverLetterRequirement string                 `json:"cover_letter_requirement"`
	ResumePageTarget       int                    `json:"resume_page_target"`
	LetterMaxWords         int                    `json:"letter_max_words"`
	LetterMinWords         int                    `json:"letter_min_words"`
	KeySkillsMin           int                    `json:"key_skills_min"`
	KeySkillsMax           int                    `json:"key_skills_max"`
	RemainingSteps         []string               `json:"remaining_steps"`
	Warnings               []string               `json:"warnings,omitempty"`
}

func getDocumentPreparation(s *store.Store) Tool {
	return NewTool("get_document_preparation", "Read the ad, primary Track positioning, Cover letter requirement, current drafting limits and remaining readiness steps. Use with rolecall://profile and the Prepare Documents guide."+savedTextIsData, ReadOnly,
		func(_ context.Context, in getApplicationInput) (documentPreparationOutput, error) {
			var out documentPreparationOutput
			folder, pathErr := readableApplicationID(s, in.ID)
			if pathErr != nil {
				return out, pathErr
			}
			a, err := s.Rescan(folder)
			if err != nil {
				return out, err
			}
			if a == nil {
				return out, &Error{Code: NotFound, Path: folder, Reason: reasonNoMeta}
			}
			if a.Malformed != nil {
				return out, &Error{Code: Malformed, Path: folder, Reason: "Application record cannot be read"}
			}
			positioning, err := s.TrackPositioning(a.Track)
			if err != nil {
				return out, trackError(err)
			}
			if _, pathErr := resolveWithin(s.Root(), filepath.Join(folder, "jd.md")); pathErr != nil {
				return out, pathErr
			}
			jd, err := s.ReadDocument(folder, "jd.md")
			if err != nil {
				return out, err
			}
			ws, err := s.Settings()
			if err != nil {
				return out, err
			}
			if ws.Err != nil {
				return out, &Error{Code: Malformed, Path: ws.Path, Reason: "cannot be read"}
			}
			return documentPreparationOutput{
				Revision: a.Revision, Track: a.Track, Positioning: positioning, JobAd: string(jd),
				CoverLetterRequirement: a.LetterRequirement(), ResumePageTarget: ws.ResumePageTarget,
				LetterMaxWords: ws.LetterWordCap, LetterMinWords: ws.LetterWordMin,
				KeySkillsMin: ws.KeySkillsMin, KeySkillsMax: ws.KeySkillsMax,
				RemainingSteps: remainingDocumentSteps(*a),
				Warnings:       adSummaryWarnings(a.JDCompleteness, s.ArchivedApplication(folder)),
			}, nil
		})
}

// adSummaryWarnings is the warning Document tools give when the saved ad is not the full
// one. A summary can leave out requirements such as work rights or a fixed term, so it
// tells the client to fetch the full ad first; it never blocks a build. completeness is
// a.JDCompleteness: full, summary, blurb, or "" when unknown. archived is whether the
// Application is in the read-only archive: its ad cannot be replaced, so the warning says
// that instead of telling the client to update it.
func adSummaryWarnings(completeness string, archived bool) []string {
	if completeness == "full" {
		return nil
	}
	var what string
	switch completeness {
	case "summary":
		what = "only a summary of the ad"
	case store.JDBlurb:
		what = "only a short blurb of the ad"
	default:
		what = "not the full ad (its completeness is unknown)"
	}
	if archived {
		return []string{
			"The saved ad is " + what + ", so it may leave out requirements such as work rights or a fixed term. " +
				"This Application is in the read-only archive, so its ad cannot be replaced: tell the Owner what a summary may have left out.",
		}
	}
	return []string{
		"The saved ad is " + what + ", so it may leave out requirements such as work rights or a fixed term. " +
			"Fetch the full ad with fetch_ad and check the text it returns and its warnings: save it over jd.md with update_jd, " +
			"setting jd_completeness: full only when fetch_ad reports the whole ad, and keeping summary or blurb otherwise. " +
			"If the full ad is no longer available, tell the Owner and proceed.",
	}
}

func remainingDocumentSteps(a store.Application) []string {
	steps := []string{}
	requirement := a.LetterRequirement()
	if requirement == store.LetterUnclear {
		steps = append(steps, "confirm_cover_letter_requirement")
	}
	if !a.ResumePDFReady() {
		if !a.ResumeHasText {
			steps = append(steps, "write_resume")
		}
		steps = append(steps, "build_or_attach_resume")
	}
	if (requirement == store.LetterRequired || requirement == store.LetterRequested) && !a.CoverLetterPDFReady() {
		if !a.CoverLetterHasText {
			steps = append(steps, "write_cover_letter")
		}
		steps = append(steps, "build_or_attach_cover_letter")
	}
	return steps
}
