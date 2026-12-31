package store

// The dry run of the Search rules over saved Applications, and the dismissal by rule: a
// port of the Plugin's former Search rules check.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BlockerMatcher is the labels of the blockers an ad's text states as requirements.
type BlockerMatcher func(adText string) []string

// BlockerCompiler builds the matcher from workspace.json's blockers and
// drop_default_blockers. The store takes it from its caller, as the matching is the
// Sweep's (internal/sweep), which the store does not import. Its errors reach the client as
// they are, so they name the entry that failed and never quote it.
type BlockerCompiler func(configured []any, dropped []string) (BlockerMatcher, error)

// RulesError is a workspace.json whose Search rules or blockers cannot be applied. Reason
// names the key and never quotes a value.
type RulesError struct{ Path, Reason string }

func (e *RulesError) Error() string { return e.Path + ": " + e.Reason }

// FilterTitle identifies a title exclusion in a rule finding. A dismissal uses the
// existing blocker reason on disk so v0.11.x can still read the record.
const FilterTitle = "title"

// RuleFinding is one Search rule an Application breaks. Certain is false for a
// borderline posting age, which the Owner judges.
type RuleFinding struct {
	Reason, Note string
	Certain      bool
}

// RuleVerdict is one Application that breaks a Search rule, with its findings in the
// order `check_rules` lists them.
type RuleVerdict struct {
	Application Application
	Findings    []RuleFinding
}

// Deciding is the finding that dismisses the Application, the first certain one. ok is
// false for a borderline verdict.
func (v RuleVerdict) Deciding() (RuleFinding, bool) {
	i := slices.IndexFunc(v.Findings, func(f RuleFinding) bool { return f.Certain })
	if i < 0 {
		return RuleFinding{}, false
	}
	return v.Findings[i], true
}

// CheckRules is every Lead or Draft a Search rule rules out or finds borderline, in Scan's
// order. One the Owner restored (filter_overruled), or that was ever sent (EverSent), is never
// listed. It writes nothing.
// The contract length rule is a preference that dismisses nothing, so it is not listed.
func (s *Store) CheckRules(compile BlockerCompiler, now time.Time) ([]RuleVerdict, error) {
	rules, blockers, err := s.checkSettings(compile)
	if err != nil {
		return nil, err
	}
	apps, err := s.Scan()
	if err != nil {
		return nil, err
	}
	texts, keys := make([]string, len(apps)), make([]adKey, len(apps))
	for i, a := range apps {
		texts[i] = adText(a.Folder)
		keys[i] = adKeyOf(a.Company, a.Recruiter, a.Title, texts[i], a.URL)
	}
	var out []RuleVerdict
	for i, a := range apps {
		if a.Malformed != nil || !a.Unsent() || a.EverSent() || a.FilterOverruled {
			continue
		}
		findings := rules.findings(a, texts[i], blockers, Today(now))
		if a.Status == StatusLead {
			if f, ok := duplicateOfOlder(apps, keys, i); ok {
				findings = append(findings, f)
			}
		}
		if len(findings) > 0 {
			out = append(out, RuleVerdict{Application: a, Findings: findings})
		}
	}
	return out, nil
}

// CheckCapture is the Search rules a Lead breaks before it is saved, by the keys and ad
// Capture would save: CheckRules' findings, apart from the duplicate one, which
// DuplicateCheck answers. It writes nothing.
func (s *Store) CheckCapture(compile BlockerCompiler, keys map[string]string, jd string, now time.Time) ([]RuleFinding, error) {
	return s.captureFindings(compile, keys, jd, now, false)
}

// CheckDiscovery also surfaces missing facts that prevent verifying a configured limit.
func (s *Store) CheckDiscovery(compile BlockerCompiler, keys map[string]string, jd string, now time.Time) ([]RuleFinding, error) {
	return s.captureFindings(compile, keys, jd, now, true)
}

func (s *Store) captureFindings(compile BlockerCompiler, keys map[string]string, jd string, now time.Time, automatic bool) ([]RuleFinding, error) {
	_, a, err := newMeta(keys, now)
	if err != nil {
		return nil, err
	}
	rules, blockers, err := s.checkSettings(compile)
	if err != nil {
		return nil, err
	}
	today := Today(now)
	findings := rules.findings(a, jd, blockers, today)
	if automatic {
		if _, known := ageOf(a.Posted, a.PostedLabel, today); rules.AgeLimit(a.Source) > 0 && !known {
			findings = append(findings, RuleFinding{Reason: FilterExpired, Note: "Unknown posting age"})
		}
		if _, limited := rules.ApplicantCap(a.Source); limited && a.Applicants == nil {
			findings = append(findings, RuleFinding{Reason: FilterApplicantCap, Note: "Unknown applicant count"})
		}
	}
	return findings, nil
}

// duplicateOfOlder is the finding for apps[i] when an Application saved before it, and not
// Dismissed, looks like the same ad. Older is by the first status_log entry, then folder,
// so of two duplicates only the later is dismissed. In the same second a filter_overruled
// one is not the older: capture_lead saved it over the other.
func duplicateOfOlder(apps []Application, keys []adKey, i int) (RuleFinding, bool) {
	saved := func(a Application) string {
		if len(a.StatusLog) == 0 {
			return ""
		}
		return a.StatusLog[0].At
	}
	a := apps[i]
	for j, other := range apps {
		if j == i || other.Malformed != nil || other.Status == StatusDismissed {
			continue
		}
		why := sameAd(keys[i], keys[j])
		order := cmp.Compare(saved(other), saved(a))
		if order == 0 && !other.FilterOverruled {
			order = cmp.Compare(other.Folder, a.Folder)
		}
		if len(why) > 0 && order < 0 {
			note := strings.Join(why, ", ") + " as " + other.Folder
			return RuleFinding{Reason: FilterDuplicate, Note: note, Certain: true}, true
		}
	}
	return RuleFinding{}, false
}

// DismissByRule dismisses a Lead or Draft a Search rule rules out: filter_reason and
// filter_note are set and a Dismissed entry appended, in one write. It reports false, and
// writes nothing, for an Application the Owner restored after a rule (filter_overruled),
// one that is no longer a Lead or Draft, or one that was ever sent (EverSent). Title
// exclusions also spare records the Owner added or imported. All checks use the record
// as it is being written.
func (s *Store) DismissByRule(folder, reason, note string, at time.Time) (bool, error) {
	byTitle := reason == FilterTitle
	if byTitle {
		reason = FilterBlocker
	}
	if !slices.Contains(FilterReasons, reason) {
		return false, fmt.Errorf("invalid filter_reason %q", reason)
	}
	return s.updateReport(folder, changeFields(func(was Application) fieldChange {
		if was.FilterOverruled || !was.Unsent() || was.EverSent() || (byTitle && was.titleRuleExempt()) {
			return fieldChange{}
		}
		return fieldChange{set: map[string]string{keyFilterNote: note, keyFilterReason: reason}, status: StatusDismissed, at: at}
	}))
}

// checkSettings reads the Search rules and compiles the blockers from workspace.json. A
// missing file sets no rules; a file or value in the wrong form is refused.
func (s *Store) checkSettings(compile BlockerCompiler) (SearchRules, BlockerMatcher, error) {
	w, err := s.readWorkspace()
	if err != nil {
		return SearchRules{}, nil, err
	}
	return w.checkSettings(compile)
}

func (w workspace) checkSettings(compile BlockerCompiler) (SearchRules, BlockerMatcher, error) {
	var rules SearchRules
	if w.ParseErr != nil {
		return rules, nil, &ParseError{Path: w.Path, Reason: w.ParseErr}
	}
	if _, err := w.schema(); err != nil {
		return rules, nil, &RulesError{Path: w.Path, Reason: "schema is not one this version reads"}
	}
	refuse := func(reason string) (SearchRules, BlockerMatcher, error) {
		return SearchRules{}, nil, &RulesError{Path: w.Path, Reason: reason}
	}
	rules, err := strictSearchRules(w.Values[settingSearchRules], w.Values[settingSources])
	if err != nil {
		return refuse(err.Error())
	}
	blockers, err := compileBlockers(w, compile)
	if err != nil {
		return SearchRules{}, nil, err
	}
	return rules, blockers, nil
}

// AdBlockers is the matcher of workspace.json's blockers alone, for reading an ad that is
// not saved: no other setting can stop it. A missing or unparsable file gives the
// defaults; a blocker entry that cannot be read is a *RulesError.
func (s *Store) AdBlockers(compile BlockerCompiler) (BlockerMatcher, error) {
	w, err := s.readWorkspace()
	if err != nil {
		return nil, err
	}
	return compileBlockers(w, compile)
}

// BlockerList is what lists the labels of the blockers a Workspace applies, from the same two
// keys a BlockerCompiler reads.
type BlockerList func(configured []any, dropped []string) ([]string, error)

// BlockerLabels names every blocker in force, the defaults included, for showing the Owner.
func (s *Store) BlockerLabels(list BlockerList) (labels []string, err error) {
	_, err = s.AdBlockers(func(configured []any, dropped []string) (BlockerMatcher, error) {
		labels, err = list(configured, dropped)
		return nil, err
	})
	return labels, err
}

func compileBlockers(w workspace, compile BlockerCompiler) (BlockerMatcher, error) {
	refuse := func(reason string) (BlockerMatcher, error) {
		return nil, &RulesError{Path: w.Path, Reason: reason}
	}
	var configured []any
	// A blockers value that is not a list reads as none.
	_ = json.Unmarshal(w.Values[settingBlockers], &configured)
	var dropped []string
	if raw := w.Values[settingDropBlockers]; raw != nil && json.Unmarshal(raw, &dropped) != nil {
		return refuse("drop_default_blockers wants a list of default blocker names")
	}
	blockers, err := compile(configured, dropped)
	if err != nil {
		// The compiler's error names the entry and says why, and never quotes it.
		return refuse(err.Error())
	}
	return blockers, nil
}

// strictSearchRules reads search_rules and each Source's own rules,
// refusing a value of the wrong shape where the Settings screen's reader lets it pass.
// Names are keyed as AgeLimit looks them up. Its errors name keys, never values.
func strictSearchRules(raw, sources json.RawMessage) (SearchRules, error) {
	out := SearchRules{ExpiryWarningDays: DefaultExpiryWarningDays, MaxApplicants: map[string]int{},
		AmbiguousAgeLabels: map[string]string{}, SourceAge: map[string]int{}}
	values := map[string]json.RawMessage{}
	if set(raw) {
		var err error
		if _, values, err = orderedObject(raw); err != nil {
			return out, fmt.Errorf("search_rules wants an object")
		}
	}
	for _, rule := range []struct {
		key   string
		least int
		dst   *int
	}{
		{RuleMaxPostingAge, 1, &out.MaxPostingAgeDays},
		{RuleExpiryWarning, 0, &out.ExpiryWarningDays},
		{RuleMaxContract, 1, &out.MaxContractMonths},
	} {
		if v := values[rule.key]; set(v) {
			n, err := whole(v, "search_rules."+rule.key, rule.least)
			if err != nil {
				return out, err
			}
			*rule.dst = n
		}
	}
	if v := values[RuleAmbiguousLabels]; !empty(v) {
		var labels map[string]string
		names, _, err := orderedObject(v)
		if err != nil || json.Unmarshal(v, &labels) != nil {
			return out, errAgeLabels
		}
		for _, name := range names {
			if labels[name] != LabelDiscard && labels[name] != LabelKeep {
				return out, errAgeLabels
			}
			out.AmbiguousAgeLabels[normaliseLabel(name)] = labels[name]
		}
	}
	if v := values[RuleMaxApplicants]; !empty(v) {
		names, caps, err := orderedObject(v)
		if err != nil {
			return out, fmt.Errorf("search_rules.max_applicants maps a source name to a cap")
		}
		for _, name := range names {
			n, err := whole(caps[name], "search_rules.max_applicants", 0)
			if err != nil {
				return out, err
			}
			out.MaxApplicants[sourceKey(name)] = n
		}
	}
	titles, err := decodeTitleExcludes(values[RuleExcludeTitles])
	if err != nil {
		return out, err
	}
	out.ExcludeTitles = titles
	return out, sourceRules(sources, &out)
}

var errAgeLabels = fmt.Errorf("search_rules.ambiguous_age_labels maps a label to %q or %q", LabelDiscard, LabelKeep)

// sourceRules adds each listed Source's own rules, which win over the global ones. An
// entry that is not an object with a name and a rules object sets none.
func sourceRules(sources json.RawMessage, out *SearchRules) error {
	var list []json.RawMessage
	_ = json.Unmarshal(sources, &list)
	for _, item := range list {
		var entry struct {
			Name  *string         `json:"name"`
			Rules json.RawMessage `json:"rules"`
		}
		var own map[string]json.RawMessage
		if json.Unmarshal(item, &entry) != nil || entry.Name == nil || json.Unmarshal(entry.Rules, &own) != nil {
			continue
		}
		name := sourceKey(*entry.Name)
		if v := own[RuleMaxApplicants]; set(v) {
			n, err := whole(v, "sources rules.max_applicants", 0)
			if err != nil {
				return err
			}
			out.MaxApplicants[name] = n
		}
		if v := own[RuleMaxPostingAge]; set(v) {
			n, err := whole(v, "sources rules.max_posting_age_days", 1)
			if err != nil {
				return err
			}
			out.SourceAge[name] = n
		}
	}
	return nil
}

// set reports a JSON value that is present and not null.
func set(v json.RawMessage) bool { return v != nil && string(bytes.TrimSpace(v)) != "null" }

// empty reports a value that holds no entries at all.
func empty(v json.RawMessage) bool {
	switch string(bytes.TrimSpace(v)) {
	case "", "null", "false", "0", `""`, "{}", "[]":
		return true
	}
	return false
}

// whole is a JSON whole number of at least least; 30.0, "30" and true are not one.
func whole(v json.RawMessage, what string, least int) (int, error) {
	n, err := strconv.Atoi(string(bytes.TrimSpace(v)))
	if err != nil || n < least {
		return 0, fmt.Errorf("%s wants a whole number of at least %d", what, least)
	}
	return n, nil
}

// findings is the rules an Application's meta.yml and its ad's text break on today: closed,
// pulled, too old, over the applicant cap, excluded by title and blocked, in that order.
func (r SearchRules) findings(a Application, text string, blockers BlockerMatcher, today time.Time) []RuleFinding {
	var out []RuleFinding
	certain := func(reason, note string) { out = append(out, RuleFinding{Reason: reason, Note: note, Certain: true}) }
	if closes, err := time.Parse(time.DateOnly, a.Closes); err == nil && closes.Before(today) {
		certain(FilterClosed, "closed "+a.Closes)
	}
	switch a.Listing {
	case "gone":
		certain(FilterPulled, "the ad is gone")
	case "closed":
		certain(FilterPulled, "the ad says it is closed")
	}
	if f, ok := r.expired(a, today); ok {
		out = append(out, f)
	}
	if limit, ok := r.MaxApplicants[sourceKey(a.Source)]; ok && a.Applicants != nil && *a.Applicants > limit {
		certain(FilterApplicantCap, fmt.Sprintf("%d applicants; %s cap %d", *a.Applicants, sourceKey(a.Source), limit))
	}
	if !a.titleRuleExempt() {
		if p := r.excludedTitle(a.Title); p != "" {
			certain(FilterTitle, "title contains "+p)
		}
	}
	if text != "" {
		if hits := blockers(text); len(hits) > 0 {
			certain(FilterBlocker, strings.Join(hits, "; "))
		}
	}
	return out
}

// Desktop Add records the Owner as the author. Historical imports record an approximate
// first Status entry, which stays in history as the Application moves.
func (a Application) titleRuleExempt() bool {
	return a.AddedBy == AddedByOwner || (len(a.StatusLog) > 0 && a.StatusLog[0].Approx)
}

// excludedTitle is the first pattern in r.ExcludeTitles that title matches as a whole word,
// ignoring case, or "". The title alone is matched: a word in the ad body never rules a role
// out. "#" and "+" count as part of a word, so "C" is not found inside "C#" or "C++".
func (r SearchRules) excludedTitle(title string) string {
	const boundary = "[^\\p{L}\\p{M}\\p{N}#+]"
	for _, p := range r.ExcludeTitles {
		if regexp.MustCompile("(?i)(?:^|" + boundary + ")" + regexp.QuoteMeta(p) + "(?:" + boundary + "|$)").MatchString(title) {
			return p
		}
	}
	return ""
}

// expired is the finding for a posting at or past its age limit. A label whose range runs
// across the limit is borderline: ambiguous_age_labels decides it, else it is uncertain.
func (r SearchRules) expired(a Application, today time.Time) (RuleFinding, bool) {
	limit := r.AgeLimit(a.Source)
	age, known := ageOf(a.Posted, a.PostedLabel, today)
	if limit == 0 || !known || !age.open && age.most < limit && age.least < limit {
		return RuleFinding{}, false
	}
	said := age.text()
	if label := strings.TrimSpace(age.label); label != "" {
		said += ` ("` + label + `")`
	}
	if age.least >= limit {
		return RuleFinding{Reason: FilterExpired, Note: fmt.Sprintf("%s; limit %d days", said, limit), Certain: true}, true
	}
	decision := r.AmbiguousAgeLabels[normaliseLabel(age.label)]
	if decision == LabelKeep {
		return RuleFinding{}, false
	}
	note := fmt.Sprintf("%s, borderline; limit %d days", said, limit)
	return RuleFinding{Reason: FilterExpired, Note: note, Certain: decision == LabelDiscard}, true
}

// postingAge is how old a posting is: exactly (least == most), at least least (open), or a
// range.
type postingAge struct {
	least, most int
	open        bool
	label       string
}

func (a postingAge) text() string {
	switch {
	case a.open:
		return fmt.Sprintf("%d+ days old", a.least)
	case a.least == a.most:
		return fmt.Sprintf("%d days old", a.least)
	}
	return fmt.Sprintf("%d-%d days old", a.least, a.most)
}

// ageOf is the best age known: the posted date wins over the site's label.
func ageOf(posted, label string, today time.Time) (postingAge, bool) {
	if t, err := time.Parse(time.DateOnly, posted); err == nil {
		// Both are midnight UTC, so the hours are whole days.
		days := max(int(today.Sub(t).Hours())/hoursPerDay, 0)
		return postingAge{least: days, most: days, label: label}, true
	}
	return parseAgeLabel(label)
}

func normaliseLabel(label string) string {
	return strings.Join(strings.Fields(strings.ToLower(label)), " ")
}

var (
	labelToday  = regexp.MustCompile(`\b(just posted|today|new|moments? ago|active today)\b`)
	labelAmount = regexp.MustCompile(`(\d+)\s*(\+)?\s*([a-z]+)`)
)

// Days an "N months ago" label can mean: sites round anything from four weeks to just
// under the next month, so "1mo ago" is 28 to 61 days.
const monthLeast, monthSpan = 28, 33

const hoursPerDay = 24

// ageUnits is each unit a label can count in: its days, and how much older than that
// many a label that rounds down can be.
var ageUnits = []struct {
	unit      *regexp.Regexp
	per, span int
}{
	{regexp.MustCompile(`^(?:h|hr|hrs|hour|hours|m|min|mins|minute|minutes)$`), 0, 0},
	{regexp.MustCompile(`^(?:d|day|days)$`), 1, 0},
	{regexp.MustCompile(`^(?:w|wk|wks|week|weeks)$`), 7, 6},
	{regexp.MustCompile(`^(?:mo|mos|mth|mths|month|months)$`), monthLeast, monthSpan},
	{regexp.MustCompile(`^(?:y|yr|yrs|year|years)$`), 365, 364},
}

// parseAgeLabel is the age a site's label gives ("14d ago", "Posted 30+ Days Ago",
// "1mo ago"). ok is false for a label that says no age.
func parseAgeLabel(label string) (postingAge, bool) {
	text := normaliseLabel(label)
	switch {
	case labelToday.MatchString(text):
		return postingAge{label: label}, true
	case strings.Contains(text, "yesterday"):
		return postingAge{least: 1, most: 1, label: label}, true
	}
	m := labelAmount.FindStringSubmatch(text)
	if m == nil {
		return postingAge{}, false
	}
	// A count too long to multiply is still far past any limit.
	const most = 1_000_000
	n, err := strconv.Atoi(m[1])
	if err != nil || n > most {
		n = most
	}
	for _, u := range ageUnits {
		if !u.unit.MatchString(m[3]) {
			continue
		}
		age := postingAge{least: n * u.per, open: m[2] != "", label: label}
		if !age.open {
			age.most = age.least + u.span
		}
		return age, true
	}
	return postingAge{}, false
}
