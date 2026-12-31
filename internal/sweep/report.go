package sweep

// The Sweep's report, jobs/sweep-candidates.md (SCHEMA.md): source health, what the
// Search rules removed, role coverage, the roles to assess, the blocked ones and the Sources left to search by hand.
//
// Job ads and servers are not trusted: every value from one is on a single line already
// (cleanCandidate), and is escaped here so it cannot open a block, a link or an image.

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// reportData is everything the report says.
type reportData struct {
	request  Request
	result   Result
	rules    store.SearchRules
	coverage []coverageRow
	sources  []ListedSource
	// catalogued reports that jobs/roles.json exists; noSearchArea that no Place is set.
	catalogued, noSearchArea bool
	// today is the local date of the Sweep and scannedAt its UTC time.
	today, scannedAt string
}

// inlineMarkup are what would turn a value into markup from the middle of a line: an
// escape, a code span, an HTML tag or comment, the joint of a link or image, and a link
// definition, which would apply to the whole document.
var inlineMarkup = strings.NewReplacer(`\`, `\\`, "`", "\\`", "<", `\<`, "](", `]\(`, "]:", `]\:`)

// inline is a value from outside, safe within a line that already holds other text.
func inline(value string) string { return inlineMarkup.Replace(value) }

var (
	blockMarker = regexp.MustCompile(`^[#>\-+*=~|_]`)
	listNumber  = regexp.MustCompile(`^([0-9]{1,9})([.)])`)
)

// opening is a value from outside that begins a line's content, where a leading marker
// would start a heading, list, quote, rule or fence.
func opening(value string) string {
	value = inline(value)
	if blockMarker.MatchString(value) {
		return `\` + value
	}
	return listNumber.ReplaceAllString(value, `$1\$2`)
}

var addressMarkup = strings.NewReplacer(" ", "%20", "<", "%3C", ">", "%3E", "`", "%60")

// address is an ad's URL on its own line. One that is no web address is shown as text.
func address(url string) string {
	lower := strings.ToLower(url)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return strings.ReplaceAll(addressMarkup.Replace(url), "](", "]%28")
	}
	return opening(url)
}

// cell is a value in a table cell.
func cell(value string) string { return strings.ReplaceAll(value, "|", "/") }

// flat is a value of the Owner's own on one line.
func flat(value string) string { return strings.Join(strings.Fields(store.DisplayText(value)), " ") }

// renderReport is jobs/sweep-candidates.md.
func renderReport(d reportData) []byte {
	r := d.result
	failed := 0
	for _, h := range r.Health {
		if !h.OK {
			failed++
		}
	}
	lines := []string{
		"# Sweep candidates",
		"",
		"Raw output of Rolecall's Sweep, from this MCP call:",
		"",
		"    " + d.call(),
		"",
		"**Not a shortlist** — nothing here has been judged",
		"against the Profile yet. The `find-jobs` skill reads each ad and records only what is worth",
		"applying for as a Lead Application (`jobs/<track>/<slug>/meta.yml` + `jd.md`).",
		"",
	}
	if d.catalogued {
		lines = append(lines, "Search catalogue: [Master role list](roles.json).", "")
	}
	summary := fmt.Sprintf("Swept %s · tracks %s · %d fetched, %d matched, %d already known",
		d.today, strings.Join(r.Tracks, ", "), r.Fetched, len(r.ToAssess)+len(r.Blocked), r.Known)
	if len(r.Filtered) > 0 {
		summary += fmt.Sprintf(", %d filtered by rules", len(r.Filtered))
	}
	if failed > 0 {
		summary += fmt.Sprintf(" · **%d source(s) FAILED**", failed)
	}
	lines = append(lines, summary, "", "Scanned at "+d.scannedAt+".", "")
	if d.noSearchArea {
		lines = append(lines, "Search area: "+noSearchArea+".", "")
	}
	if r.Unrecognised > 0 {
		lines = append(lines, fmt.Sprintf("Search area: %d role(s) kept with an unrecognised location. Check where", r.Unrecognised),
			"they are before saving them.", "")
	}
	lines = append(lines, healthLines(r.Health, failed)...)
	lines = append(lines, labelLines(d.sources)...)
	lines = append(lines, ruleLines(d.rules, r.Filtered)...)
	lines = append(lines, coverageLines(d.coverage)...)
	lines = append(lines, "---", "", fmt.Sprintf("## To assess (%d)", len(r.ToAssess)), "")
	for _, role := range r.ToAssess {
		lines = append(lines, roleLines(role)...)
	}
	if len(r.Blocked) > 0 {
		lines = append(lines, fmt.Sprintf("## Blocked (%d)", len(r.Blocked)), "",
			"Visa, citizenship or clearance signals found in the ad text.", "")
		for _, role := range r.Blocked {
			lines = append(lines, fmt.Sprintf("- **%s** — %s — %s", inline(role.Title), inline(role.Company),
				inline(flat(strings.Join(role.Blockers, "; ")))), "  "+address(role.URL))
			lines = append(lines, matchLines(role.Matches)...)
			lines = append(lines, "")
		}
	}
	lines = append(lines, manualLines(d.sources, d.rules)...)
	return []byte(strings.Join(lines, "\n"))
}

// call is the run_sweep call that produced the report. Track and source were checked
// against the Workspace's and the platforms, so neither is free text.
func (d reportData) call() string {
	out := "run_sweep"
	if d.request.Track != "" {
		out += " track=" + flat(d.request.Track)
	}
	if d.request.Source != "" {
		out += " source=" + d.request.Source
	}
	if d.request.AllLocations {
		out += " all_locations=true"
	}
	return out
}

func roleLines(role Role) []string {
	where := "- " + opening(role.Location)
	if role.Closes != "" {
		where += " · closes " + inline(role.Closes)
	}
	where += " · " + strings.Join(role.Tracks, "/")
	if role.TypeHint != "" {
		where += " · " + inline(role.TypeHint)
	}
	for _, label := range role.Favourable {
		where += " `" + label + "`"
	}
	source := "- source: `" + strings.ReplaceAll(role.Source, "`", "'") + "`"
	if role.Content == "" {
		source += "  **(no ad text — fetch it)**"
	}
	lines := []string{
		fmt.Sprintf("### %s — %s", inline(role.Title), inline(role.Company)),
		where,
		"- " + address(role.URL),
		source,
	}
	if role.Posted != "" {
		lines = append(lines, "- posted: "+inline(role.Posted))
	}
	return append(append(lines, matchLines(role.Matches)...), "")
}

func matchLines(matches []Match) []string {
	lines := make([]string, len(matches))
	for i, m := range matches {
		lines[i] = fmt.Sprintf("- match: `%s` · %s · %s · %s · title contains `%s`",
			flat(m.ID), flat(m.Title), flat(m.Track), m.Priority, flat(m.Term))
	}
	return lines
}

func coverageLines(rows []coverageRow) []string {
	if len(rows) == 0 {
		return []string{"## Role coverage", "",
			"No `jobs/roles.json` catalogue in this Workspace, so postings are matched by",
			"the built-in title keywords for each track. Add the catalogue to record",
			"coverage per role family.", ""}
	}
	lines := []string{"## Role coverage", "",
		"Counts are title matches in unique fetched postings, not fit verdicts or a market-wide search.",
		"Known, outside location, blocked and to assess divide the title matches into outcomes.",
		"Partial means a source filter was used or a source failed. Not searched means the track",
		"was excluded or no sources ran. Manual searches are not counted here.", "",
		"| Role family | Role | Track | Priority | Title matches | Known | Outside location | Blocked | To assess | Coverage |",
		"| :-- | :-- | :-- | :-- | --: | --: | --: | --: | --: | :-- |"}
	for _, row := range rows {
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s | %d | %d | %d | %d | %d | %s |",
			cell(flat(row.id)), cell(flat(row.title)), cell(flat(row.track)), row.priority,
			row.matched, row.known, row.outside, row.blocked, row.candidates, row.coverage))
	}
	return append(lines, "")
}

func healthLines(health []SourceHealth, failed int) []string {
	lines := []string{"## Source health", ""}
	if failed > 0 {
		lines = append(lines, fmt.Sprintf("**%d of %d sources FAILED** — their jobs are missing from this "+
			"sweep, not absent from the market.", failed, len(health)), "")
	}
	lines = append(lines, "Jobs found passed every rule: a Track, the Search area, the Search rules and the blockers. Saved ones count.", "",
		"| Source | Target | Status | Jobs | Jobs found | Note |", "| :-- | :-- | :-- | --: | --: | :-- |")
	for _, h := range health {
		status := "ok"
		switch {
		case !h.OK && h.Access != accessError:
			status = "**FAILED** (" + h.Access + ")"
		case !h.OK:
			status = "**FAILED**"
		case h.Incomplete != nil && h.Incomplete.Missing > 0:
			status = fmt.Sprintf("ok, **%d missing**", h.Incomplete.Missing)
		case h.Incomplete != nil:
			status = "ok, **some missing**"
		case h.TextCut:
			status = "ok, **some ad text missing**"
		case h.Count == 0:
			status = "ok (0 posted)"
		}
		found := strconv.Itoa(h.Found)
		if !h.OK {
			found = "—"
		}
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %d | %s | %s |",
			h.Platform, cell(inline(flat(h.Target))), status, h.Count, found, cell(inline(h.Note))))
	}
	return append(lines, "")
}

// labelLines are the labels of the Sources the Sweep reads. Those searched by hand have
// theirs in manualLines.
func labelLines(sources []ListedSource) []string {
	var lines []string
	for _, src := range sources {
		if src.Type != store.SourceAPI {
			continue
		}
		off := ""
		if !src.On() {
			off = " (disabled)"
		}
		lines = append(lines, fmt.Sprintf("- **%s**%s — %s", inline(flat(src.Name)), off, src.Trust.labelText()))
	}
	if lines == nil {
		return nil
	}
	return append(append([]string{"## Source labels", ""}, lines...), "")
}

// ruleLines says how many roles each Search rule removed, and which, so nothing vanishes
// unseen.
func ruleLines(rules store.SearchRules, filtered []FilteredRole) []string {
	lines := []string{"## Filtered by Search rules", ""}
	var active []string
	if rules.MaxPostingAgeDays > 0 {
		active = append(active, fmt.Sprintf("posting age under %d days", rules.MaxPostingAgeDays))
	}
	for _, name := range slices.Sorted(maps.Keys(rules.SourceAge)) {
		active = append(active, fmt.Sprintf("%s: posting age under %d days", flat(name), rules.SourceAge[name]))
	}
	for _, name := range slices.Sorted(maps.Keys(rules.MaxApplicants)) {
		active = append(active, fmt.Sprintf("%s: at most %d applicants (checked by hand; APIs give no count)",
			flat(name), rules.MaxApplicants[name]))
	}
	if len(rules.ExcludeTitles) > 0 {
		active = append(active, "titles matching "+strings.Join(rules.ExcludeTitles, ", "))
	}
	if len(active) == 0 {
		return append(lines, "No Search rules set (workspace.json `search_rules`).", "")
	}
	lines = append(lines, "Rules: "+strings.Join(active, "; ")+".", "", "| Rule | Removed |", "| :-- | --: |")
	var reasons []string
	counts := map[string]int{}
	for _, f := range filtered {
		if counts[f.Reason] == 0 {
			reasons = append(reasons, f.Reason)
		}
		counts[f.Reason]++
	}
	for _, reason := range reasons {
		lines = append(lines, fmt.Sprintf("| %s | %d |", reason, counts[reason]))
	}
	if len(reasons) == 0 {
		lines = append(lines, "| (none) | 0 |")
	}
	lines = append(lines, "")
	for _, f := range filtered {
		lines = append(lines, fmt.Sprintf("- %s — %s — %s: %s", opening(f.Title), inline(f.Company), f.Reason, inline(f.Note)))
	}
	if len(filtered) > 0 {
		lines = append(lines, "")
	}
	return lines
}

// manualLines are the Sources to search by hand, with what it takes to read them.
func manualLines(entries []ListedSource, rules store.SearchRules) []string {
	lines := []string{"## Not reachable by the Sweep", ""}
	for _, e := range entries {
		if e.Type == store.SourceAPI {
			continue
		}
		if !e.On() {
			lines = append(lines, fmt.Sprintf("- ~~%s~~ (disabled) · %s", flat(e.Name), e.Trust.labelText()))
			continue
		}
		bits := []string{e.Type, "access: " + e.AccessText(), e.Trust.labelText()}
		if e.URL != "" {
			bits = append(bits, flat(e.URL))
		}
		lines = append(lines, fmt.Sprintf("- **%s** — %s", flat(e.Name), strings.Join(bits, " · ")))
		if e.Trust.SucceededOn != "" {
			lines = append(lines, "  - last swept: "+e.Trust.SucceededOn)
		}
		if e.Trust.Problem != "" {
			lines = append(lines, "  - **problem**: "+inline(e.Trust.Problem))
		}
		for _, link := range e.SearchLinks {
			lines = append(lines, fmt.Sprintf("  - %s: %s", flat(link.Place), flat(link.URL)))
		}
		if e.SearchURL != "" && len(e.SearchLinks) == 0 {
			lines = append(lines, "  - location search template: "+flat(e.SearchURL))
		}
		if e.AgeFormat != "" {
			lines = append(lines, "  - posting age reads like: "+flat(e.AgeFormat))
		}
		if e.ApplicantsFormat != "" {
			lines = append(lines, "  - applicant count reads like: "+flat(e.ApplicantsFormat))
		}
		var own []string
		if limit, ok := rules.ApplicantCap(e.Name); ok {
			own = append(own, fmt.Sprintf("at most %d applicants", limit))
		}
		if days := rules.AgeLimit(e.Name); days > 0 {
			own = append(own, fmt.Sprintf("posted under %d days ago", days))
		}
		if len(own) > 0 {
			lines = append(lines, "  - rules: "+strings.Join(own, ", "))
		}
		if e.Notes != "" {
			lines = append(lines, "  - "+flat(e.Notes))
		}
	}
	return append(lines, "- Sources without a public API need the skill's WebSearch path. Record every one",
		"  searched, and why any could not be (403, login wall, Cloudflare), in the hand-back.",
		"")
}
