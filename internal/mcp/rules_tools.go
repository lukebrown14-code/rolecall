package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/build"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// rulesTools is the Search rules and drift part of the table (docs/mcp.md): check_rules
// and profile_drift only read, apply_rules dismisses. None reaches the network.
func rulesTools(s *store.Store) []Tool {
	return []Tool{
		checkRules(s),
		applyRules(s),
		profileDrift(s),
	}
}

// ruleReason is one Search rule an Application breaks.
type ruleReason struct {
	Reason  string `json:"reason" jsonschema:"the filter_reason the rule records"`
	Note    string `json:"note" jsonschema:"what about the Application breaks the rule"`
	Certain bool   `json:"certain" jsonschema:"false for a borderline posting age the Owner must judge"`
}

// ruleRow is one Application that breaks a Search rule.
type ruleRow struct {
	applicationRow
	Documents string       `json:"documents,omitempty" jsonschema:"Ready or Written"`
	Reasons   []ruleReason `json:"reasons"`
}

type checkRulesInput struct {
	IncludeDrafts bool `json:"include_drafts,omitempty" jsonschema:"list Drafts a rule rules out in would_dismiss, not apart in drafts"`
}

type checkRulesOutput struct {
	WouldDismiss []ruleRow `json:"would_dismiss" jsonschema:"what apply_rules would dismiss"`
	Drafts       []ruleRow `json:"drafts" jsonschema:"Drafts a rule rules out, dismissed only with include_drafts"`
	Borderline   []ruleRow `json:"borderline" jsonschema:"kept until the Owner decides"`
}

// checkRules is docs/mcp.md's check_rules, `rules.py check` without --apply.
func checkRules(s *store.Store) Tool {
	return NewTool("check_rules", "Dry run of the Search rules over saved Leads and Drafts: what a rule would dismiss and why. Writes nothing; show the Owner before apply_rules.", ReadOnly,
		func(_ context.Context, in checkRulesInput) (checkRulesOutput, error) {
			out := checkRulesOutput{WouldDismiss: []ruleRow{}, Drafts: []ruleRow{}, Borderline: []ruleRow{}}
			verdicts, err := verdictsNow(s, time.Now())
			if err != nil {
				return out, err
			}
			for _, v := range verdicts {
				row := ruleRowOf(s.Root(), v)
				switch _, decided := v.Deciding(); {
				case !decided:
					out.Borderline = append(out.Borderline, row)
				case v.Application.Status == store.StatusDraft && !in.IncludeDrafts:
					out.Drafts = append(out.Drafts, row)
				default:
					out.WouldDismiss = append(out.WouldDismiss, row)
				}
			}
			return out, nil
		})
}

func ruleRowOf(root string, v store.RuleVerdict) ruleRow {
	row := ruleRow{applicationRow: rowOf(root, v.Application), Documents: v.Application.Documents, Reasons: []ruleReason{}}
	for _, f := range v.Findings {
		row.Reasons = append(row.Reasons, ruleReason{Reason: f.Reason, Note: f.Note, Certain: f.Certain})
	}
	return row
}

// verdictsNow runs the Search rules over the Workspace with the Sweep's blocker matching.
func verdictsNow(s *store.Store, now time.Time) ([]store.RuleVerdict, error) {
	verdicts, err := s.CheckRules(compileBlockers, now)
	var bad *store.RulesError
	if errors.As(err, &bad) {
		return nil, &Error{Code: Malformed, Path: bad.Path, Reason: bad.Reason}
	}
	return verdicts, err
}

func compileBlockers(configured []any, dropped []string) (store.BlockerMatcher, error) {
	blockers, err := sweep.BlockersFor(configured, dropped)
	if err != nil {
		return nil, err
	}
	return func(adText string) []string {
		// BlockerHits reads a nil list as the defaults; an emptied list matches nothing.
		if len(blockers) == 0 {
			return nil
		}
		return sweep.BlockerHits(adText, blockers)
	}, nil
}

type applyRulesInput struct {
	IDs           []string `json:"ids" jsonschema:"Application ids from a check_rules result, after the Owner has confirmed them"`
	IncludeDrafts bool     `json:"include_drafts,omitempty" jsonschema:"also dismiss the Drafts among ids"`
}

// ruleResult is what apply_rules did with one id.
type ruleResult struct {
	ID        string `json:"id"`
	Dismissed bool   `json:"dismissed"`
	Reason    string `json:"reason,omitempty" jsonschema:"the filter_reason recorded"`
	Note      string `json:"note,omitempty" jsonschema:"the filter_note recorded"`
	Code      Code   `json:"code,omitempty" jsonschema:"why it was not dismissed"`
	Message   string `json:"message,omitempty"`
}

type applyRulesOutput struct {
	Dismissed []string     `json:"dismissed" jsonschema:"the ids now Dismissed by a rule"`
	Results   []ruleResult `json:"results" jsonschema:"one per id"`
}

// applyRules is docs/mcp.md's apply_rules, `rules.py check --apply` over the named ids.
// The rules are run again here, so an id dismisses only what a rule still rules out. One
// id's failure does not stop the others.
func applyRules(s *store.Store) Tool {
	return NewTool("apply_rules", "Dismiss the named Applications that a Search rule still rules out, recording filter_reason. Ids come from check_rules.", Destructive,
		func(_ context.Context, in applyRulesInput) (applyRulesOutput, error) {
			out := applyRulesOutput{Dismissed: []string{}, Results: []ruleResult{}}
			if len(in.IDs) == 0 {
				return out, &Error{Code: Invalid, Reason: "apply_rules needs ids from a check_rules result"}
			}
			now := time.Now()
			// One run for the whole call: dismissing one of two duplicates does not
			// change the verdict on the other part way through.
			verdicts, err := verdictsNow(s, now)
			if err != nil {
				return out, err
			}
			found := map[string]store.RuleVerdict{}
			for _, v := range verdicts {
				found[v.Application.Folder] = v
			}
			for i, id := range in.IDs {
				if slices.Contains(in.IDs[:i], id) {
					continue
				}
				result := ruleResult{ID: id}
				finding, e := dismissByRule(s, id, found, in.IncludeDrafts, now)
				if e != nil {
					result.Code, result.Message = e.Code, e.Error()
				} else {
					result.Dismissed, result.Reason, result.Note = true, finding.Reason, finding.Note
					out.Dismissed = append(out.Dismissed, id)
				}
				out.Results = append(out.Results, result)
			}
			return out, nil
		})
}

// dismissByRule dismisses one Application the verdicts rule out, or says why not.
func dismissByRule(s *store.Store, id string, found map[string]store.RuleVerdict, includeDrafts bool, now time.Time) (store.RuleFinding, *Error) {
	var none store.RuleFinding
	folder, e := resolveApplicationID(s.Root(), id)
	if e != nil {
		return none, e
	}
	a, err := s.Rescan(folder)
	if err != nil {
		return none, toError(err)
	}
	refused := func(reason string) (store.RuleFinding, *Error) {
		return none, &Error{Code: Refused, Path: folder, Reason: reason}
	}
	switch {
	case a == nil:
		return none, &Error{Code: NotFound, Path: folder, Reason: reasonNoMeta}
	case a.Malformed != nil:
		return none, toError(a.Malformed)
	case a.FilterOverruled:
		return refused("was restored by the Owner after a Search rule, so no rule dismisses it again")
	case !a.Unsent():
		return refused(fmt.Sprintf("is %s; a rule dismisses only a Lead or a Draft", a.Status))
	}
	verdict, ok := found[folder]
	if !ok {
		return refused("breaks no Search rule now")
	}
	finding, decided := verdict.Deciding()
	switch {
	case !decided:
		return refused("is borderline, so the Owner decides")
	case a.Status == store.StatusDraft && !includeDrafts:
		return refused("is a Draft; pass include_drafts to dismiss it")
	}
	written, err := s.DismissByRule(folder, finding.Reason, finding.Note, now)
	if errors.Is(err, store.ErrConflict) {
		return refused("kept changing while it was being written; try again")
	}
	if err != nil {
		return none, toError(err)
	}
	if !written {
		return refused("changed during the call; run check_rules again")
	}
	return finding, nil
}

// driftedDocument is one Document that no longer matches the Profile.
type driftedDocument struct {
	ID       string   `json:"id" jsonschema:"the Application folder, relative to jobs/"`
	Document string   `json:"document" jsonschema:"resume.md or cover-letter.md"`
	Reasons  []string `json:"reasons"`
}

type profileDriftInput struct {
	ID string `json:"id,omitempty" jsonschema:"check only this Lead or Draft (Track/slug)"`
}

type profileDriftOutput struct {
	Stale []driftedDocument `json:"stale"`
}

// profileDrift is docs/mcp.md's profile_drift, drift.py without its URL check.
func profileDrift(s *store.Store) Tool {
	return NewTool("profile_drift", "List the unsent Resumes and Cover letters (Leads and Drafts) that state facts the Profile no longer backs. Run it after a Profile edit.", ReadOnly,
		func(_ context.Context, in profileDriftInput) (profileDriftOutput, error) {
			out := profileDriftOutput{Stale: []driftedDocument{}}
			folder := ""
			if in.ID != "" {
				var e *Error
				if folder, e = driftFolder(s, in.ID); e != nil {
					return out, e
				}
			}
			drifted, err := s.Drift(folder, factErrors)
			if err != nil {
				return out, err
			}
			for _, d := range drifted {
				out.Stale = append(out.Stale, driftedDocument{ID: applicationID(s.Root(), d.Folder), Document: d.Document, Reasons: d.Reasons})
			}
			return out, nil
		})
}

// driftFolder is the folder of the one Application profile_drift was asked about. A sent
// one is refused, as an empty answer would read as "its Documents match".
func driftFolder(s *store.Store, id string) (string, *Error) {
	folder, e := resolveApplicationID(s.Root(), id)
	if e != nil {
		return "", e
	}
	a, err := s.Rescan(folder)
	switch {
	case err != nil:
		return "", toError(err)
	case a == nil:
		return "", &Error{Code: NotFound, Path: folder, Reason: reasonNoMeta}
	case a.Malformed != nil:
		return "", toError(a.Malformed)
	case !a.Unsent():
		return "", &Error{Code: Refused, Path: folder, Reason: fmt.Sprintf("is %s; only a Lead or Draft is checked", a.Status)}
	}
	return folder, nil
}

// factErrors is the Build's fact gate over one Document.
func factErrors(master, projects, text string, letter bool) []string {
	return build.Gates{Profile: build.Profile{Master: master, Projects: projects}}.FactErrors(text, letter)
}
