package store

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ExperienceHeading and ExperienceTotalsHeading are the Profile sections used by the check.
const (
	ExperienceHeading       = "Experience"
	ExperienceTotalsHeading = "Experience totals"
	monthsPerYear           = 12
)

// ExperienceTotal compares a stated figure with the inclusive calendar months its
// selected Experience entries support. Part-time months are a subset of the total.
type ExperienceTotal struct {
	Name        string   `json:"name"`
	Stated      string   `json:"stated,omitempty"`
	Roles       []string `json:"roles"`
	Undated     []string `json:"undated,omitempty"`
	MinMonths   int      `json:"min_months"`
	MaxMonths   int      `json:"max_months"`
	PartTimeMin int      `json:"part_time_min_months"`
	PartTimeMax int      `json:"part_time_max_months"`
	Warning     bool     `json:"warning"`
	Key         string   `json:"key,omitempty"`
}

type experienceClaim struct {
	name, figure string
	years        float64
	roles        []string
}

type datedExperience struct {
	name, from, to    string
	current, partTime bool
}

var (
	experienceYears  = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty)(\+)?[ -]+years?\b`)
	experienceKeep   = regexp.MustCompile(`(?m)^<!-- rolecall:keep-experience ([0-9a-f]{64}) -->\r?\n(?:\r?\n)?`)
	experienceFigure = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?\+?$`)
)

var yearWords = strings.Fields("one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty")

// ExperienceTotals reads structured claims and year figures in the Summary and
// Headlines. When the Profile has dated entries but no claim, it reports the total.
func ExperienceTotals(text string, today time.Time) []ExperienceTotal {
	var roles []datedExperience
	var claims, proseClaims []experienceClaim
	for _, section := range profileSpans(text) {
		body, _ := splitComments(strings.ReplaceAll(text[section.bodyStart:section.bodyEnd], "\r\n", "\n"))
		switch section.heading {
		case ExperienceHeading:
			for _, entry := range ParseProfileEntries(profileEntryKinds[ExperienceHeading], body).List {
				roles = append(roles, experienceDates(entry))
			}
		case ExperienceTotalsHeading:
			claims = append(claims, structuredExperienceClaims(body)...)
		case "Summary", "Headlines", "Headlines (approved per track)":
			fenced := false
			for line := range strings.Lines(body) {
				if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
					fenced = !fenced
					continue
				}
				if fenced {
					continue
				}
				for _, match := range experienceYears.FindAllStringSubmatch(line, -1) {
					number, err := strconv.ParseFloat(match[1], 64)
					if err != nil {
						word := slices.Index(yearWords, strings.ToLower(match[1]))
						if word < 0 {
							continue
						}
						number = float64(word + 1)
					}
					proseClaims = append(proseClaims, experienceClaim{name: section.heading, figure: match[0], years: number})
				}
			}
		}
	}
	for _, claim := range proseClaims {
		// A structured claim supplies the scope for matching figures in prose.
		if !slices.ContainsFunc(claims, func(other experienceClaim) bool { return other.years == claim.years }) {
			claims = append(claims, claim)
		}
	}
	if len(claims) == 0 && len(roles) > 0 {
		claims = []experienceClaim{{name: "All Experience"}}
	}
	now := today.Year()*monthsPerYear + int(today.Month()) - 1
	var totals []ExperienceTotal
	kept := experienceKeepKeys(text)
	for _, claim := range claims {
		total := calculateExperience(claim, roles, now)
		if total.Warning && slices.Contains(kept, total.Key) {
			total.Warning = false
		}
		totals = append(totals, total)
	}
	return totals
}

func experienceDates(entry ProfileEntry) datedExperience {
	if entry.Plain {
		// Older entries can contain other fields or prose. Read their metadata
		// above the first bullet without changing what the editor can round-trip.
		_, lines, _ := strings.Cut(entry.Source, "\n")
		for line := range strings.SplitSeq(lines, "\n") {
			if isBullet(strings.TrimSpace(line)) {
				break
			}
			if match := entryLine.FindStringSubmatch(line); match != nil {
				entry.setLine(match[2], match[3])
			}
		}
	}
	name, _, _ := strings.Cut(entry.Source, "\n")
	return datedExperience{strings.TrimSpace(strings.TrimPrefix(name, blockStart)), entry.From, entry.To,
		entry.Current, strings.EqualFold(entry.Schedule, "part-time")}
}

func structuredExperienceClaims(body string) []experienceClaim {
	var claims []experienceClaim
	for _, block := range splitEntries(body, func(line string) bool { return strings.HasPrefix(line, blockStart) })[1:] {
		lines := strings.Split(block, "\n")
		claim := experienceClaim{name: strings.TrimSpace(strings.TrimPrefix(lines[0], blockStart))}
		for _, line := range lines[1:] {
			if match := entryLine.FindStringSubmatch(line); match != nil {
				switch match[2] {
				case "Years":
					claim.figure = match[3]
				case "Roles":
					for name := range strings.SplitSeq(match[3], "|") {
						if name = strings.TrimSpace(name); name != "" {
							claim.roles = append(claim.roles, name)
						}
					}
				}
			}
		}
		if !experienceFigure.MatchString(claim.figure) {
			continue
		}
		years, err := strconv.ParseFloat(strings.TrimSuffix(claim.figure, "+"), 64)
		if err == nil {
			claim.years, claim.figure = years, claim.figure+" years"
			claims = append(claims, claim)
		}
	}
	return claims
}

func calculateExperience(claim experienceClaim, roles []datedExperience, now int) ExperienceTotal {
	total := ExperienceTotal{Name: claim.name, Stated: claim.figure, Roles: []string{}}
	var all, partTime monthBounds
	var inputs []string
	for _, role := range roles {
		if len(claim.roles) > 0 && !slices.Contains(claim.roles, role.name) {
			continue
		}
		total.Roles = append(total.Roles, role.name)
		// The key depends on what the Owner entered, including the fact that an
		// end is current. A change in today's date alone keeps the same key.
		inputs = append(inputs, strings.Join([]string{role.name, role.from, role.to, strconv.FormatBool(role.current)}, "\x00"))
		if !all.add(role, now) {
			total.Undated = append(total.Undated, role.name)
		} else if role.partTime {
			partTime.add(role, now)
		}
	}
	for _, name := range claim.roles {
		if !slices.Contains(total.Roles, name) {
			total.Undated = append(total.Undated, name)
		}
	}
	total.MinMonths, total.MaxMonths = all.count()
	total.PartTimeMin, total.PartTimeMax = partTime.count()
	if claim.figure != "" {
		slices.Sort(inputs)
		scope := slices.Clone(claim.roles)
		slices.Sort(scope)
		total.Key = profileRevision([]byte(strings.Join([]string{claim.name, claim.figure, strings.Join(scope, "\x00"), strings.Join(inputs, "\x01")}, "\x02")))
		total.Warning = claim.years*monthsPerYear > float64(total.MaxMonths)
	}
	return total
}

type experienceMonths struct{ first, last int }

type monthBounds struct {
	possible, required, flexible []experienceMonths
}

func (b *monthBounds) add(role datedExperience, now int) bool {
	start, startOK := profileMonth(role.from)
	end, endOK := profileMonth(role.to)
	if role.current {
		end, endOK = experienceMonths{now, now}, true
	}
	if !startOK || !endOK || start.first > end.last || start.first > now {
		return false
	}
	end.first, end.last = min(end.first, now), min(end.last, now)
	possible := experienceMonths{start.first, end.last}
	b.possible = append(b.possible, possible)
	if start.last <= end.first {
		b.required = append(b.required, experienceMonths{start.last, end.first})
	} else {
		// The endpoint ranges overlap. A single month in their intersection
		// can satisfy the role, including a role that started and ended in one year.
		b.flexible = append(b.flexible, experienceMonths{max(start.first, end.first), min(start.last, end.last)})
	}
	return true
}

func (b monthBounds) count() (int, int) {
	// Choose the last available month for each flexible role that does not
	// already intersect a required month. This minimizes added months.
	slices.SortFunc(b.flexible, func(a, b experienceMonths) int { return cmp.Compare(a.last, b.last) })
	for _, role := range b.flexible {
		if !slices.ContainsFunc(b.required, func(span experienceMonths) bool {
			return span.first <= role.last && role.first <= span.last
		}) {
			b.required = append(b.required, experienceMonths{role.last, role.last})
		}
	}
	return countMonths(b.required), countMonths(b.possible)
}

func countMonths(spans []experienceMonths) int {
	slices.SortFunc(spans, func(a, b experienceMonths) int { return cmp.Compare(a.first, b.first) })
	count, end := 0, -1
	for _, span := range spans {
		count += max(0, span.last-max(end+1, span.first)+1)
		end = max(end, span.last)
	}
	return count
}

func profileMonth(value string) (experienceMonths, bool) {
	for _, layout := range []string{"2006-01", "Jan 2006", "January 2006", "2006"} {
		date, err := time.Parse(layout, value)
		if err == nil && date.Year() > 0 {
			first := date.Year()*monthsPerYear + int(date.Month()) - 1
			if layout == "2006" {
				return experienceMonths{first, first + monthsPerYear - 1}, true
			}
			return experienceMonths{first, first}, true
		}
	}
	return experienceMonths{}, false
}

func experienceKeepComment(key string) string {
	return "<!-- rolecall:keep-experience " + key + " -->"
}

// experienceKeepKeys reads acknowledgements from the Profile preamble.
func experienceKeepKeys(text string) []string {
	if spans := profileSpans(text); len(spans) > 0 {
		text = text[:spans[0].start]
	}
	var keys []string
	for _, match := range experienceKeep.FindAllStringSubmatch(text, -1) {
		keys = append(keys, match[1])
	}
	return keys
}

func insertExperienceKeep(text, key string) string {
	at := len(text)
	if spans := profileSpans(text); len(spans) > 0 {
		at = spans[0].start
	}
	ending := lineEnding(text)
	return text[:at] + experienceKeepComment(key) + ending + ending + text[at:]
}

// carryExperienceKeeps keeps acknowledgements whose inputs still match, even when
// a whole-file edit leaves the comments out. An edited figure needs a fresh keep
// even if its earlier value is entered again later.
func carryExperienceKeeps(before, after string) string {
	old := experienceKeepKeys(before)
	if len(old) == 0 && !experienceKeep.MatchString(after) {
		return after
	}
	after = experienceKeep.ReplaceAllString(after, "")
	totals := ExperienceTotals(after, time.Time{})
	for _, key := range old {
		if slices.ContainsFunc(totals, func(total ExperienceTotal) bool { return total.Key == key }) {
			after = insertExperienceKeep(after, key)
		}
	}
	return after
}

// DraftExperienceTotals checks proposed text with the acknowledgements that would
// survive saving it over this revision of the Profile.
func (p ProfileDoc) DraftExperienceTotals(text string, today time.Time) []ExperienceTotal {
	return ExperienceTotals(carryExperienceKeeps(string(p.data), text), today)
}

// KeepExperienceTotal acknowledges a current warning at the given Profile revision.
func (s *Store) KeepExperienceTotal(key, revision string, today time.Time) error {
	return s.exclusively(func(tx *Store) error {
		doc, err := tx.ReadMasterProfile()
		if err != nil {
			return err
		}
		if doc.Revision() != revision {
			return ErrProfileChanged
		}
		text := string(doc.Bytes())
		if !slices.ContainsFunc(ExperienceTotals(text, today), func(total ExperienceTotal) bool {
			return total.Warning && total.Key == key
		}) {
			return errors.New("that experience warning is no longer current")
		}
		return tx.replaceProfile(masterProfileName, []byte(insertExperienceKeep(text, key)), revision)
	})
}
