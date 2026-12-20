package app

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The ad's pay and terms, the Owner's expected salary and the visa limits are read and
// validated by store; what follows is how they are worded and what they add up to.

// TermText is the ad's terms: "contract · 6 months · extension possible".
func TermText(f store.AdFacts) string {
	var parts []string
	if f.EmploymentType != "" {
		parts = append(parts, f.EmploymentType)
	}
	if f.TermMonths != nil {
		unit := "months"
		if *f.TermMonths == 1 {
			unit = "month"
		}
		parts = append(parts, fmt.Sprintf("%d %s", *f.TermMonths, unit))
	}
	if f.Extension != "" {
		parts = append(parts, "extension "+f.Extension)
	}
	return strings.Join(parts, " · ")
}

// StatedPay formats the amount, period and currency as advertised.
func StatedPay(f store.AdFacts) string {
	if f.PayMin == nil {
		return ""
	}
	stated := "$" + fieldMoney(*f.PayMin)
	if f.PayMax != nil && *f.PayMax != *f.PayMin {
		stated += "–" + fieldMoney(*f.PayMax)
	}
	if f.PayUnit != "" {
		stated += "/" + f.PayUnit
	}
	if f.Currency != "" {
		stated += " " + f.Currency
	}
	return stated
}

// PayText is the ad's pay as stated, then the yearly AUD estimate:
// "$900–1,100/day AUD · ~A$207k–253k/yr", and a warning when the unit looks wrong. fx is
// workspace.json pay_fx.
func PayText(f store.AdFacts, fx map[string]float64) (text, warn string) {
	if f.PayMin == nil {
		return "", ""
	}
	stated := StatedPay(f)
	est := store.EstimatePay(f, fx)
	if est.OK {
		lo, hi := store.RoundThousands(est.MinAUD), store.RoundThousands(est.MaxAUD)
		yr := fmt.Sprintf("~A$%dk", lo)
		if hi != lo {
			yr += fmt.Sprintf("–%dk", hi)
		}
		stated += " · " + yr + "/yr"
	}
	return stated, est.Mislabel
}

// fieldDigitGroup is the digits between thousands separators; fieldCentEpsilon is the
// least fraction fieldMoney shows as cents.
const (
	fieldDigitGroup  = 3
	fieldCentEpsilon = 0.0001
)

// fieldMoney is an amount with thousands separators, keeping cents only when it has them.
func fieldMoney(v float64) string {
	whole := int64(v)
	s := strconv.FormatInt(whole, 10)
	for i := len(s) - fieldDigitGroup; i > 0; i -= fieldDigitGroup {
		s = s[:i] + "," + s[i:]
	}
	if frac := v - float64(whole); frac > fieldCentEpsilon {
		s += strings.TrimPrefix(strconv.FormatFloat(frac, 'f', 2, 64), "0")
	}
	return s
}

// fieldSalaryBasisWords are how a salary_basis reads on screen.
var fieldSalaryBasisWords = map[string]string{
	store.SalaryBase:      "base",
	store.SalaryInclSuper: "incl. super",
}

// SalaryParts are the expected salary as the Owner gave it: the figure and its basis
// ("$160,000 incl. super"), then the words typed or picked when they say more than the
// figure does (`said "$150k – $160k"`). Empty when nothing was recorded.
func SalaryParts(s store.SalaryExpectation) []string {
	var figure []string
	if s.SalaryExpected != nil {
		figure = append(figure, "$"+fieldMoney(*s.SalaryExpected))
	}
	if words := fieldSalaryBasisWords[s.SalaryBasis]; words != "" {
		figure = append(figure, words)
	}
	var parts []string
	if len(figure) > 0 {
		parts = append(parts, strings.Join(figure, " "))
	}
	if said := strings.TrimSpace(s.SalaryStatedAs); said != "" && !fieldRestatesSalary(said, s.SalaryExpected) {
		parts = append(parts, `said "`+said+`"`)
	}
	return parts
}

// fieldRestatesSalary reports that said is only the figure again: "160000", "$160,000".
func fieldRestatesSalary(said string, figure *float64) bool {
	if figure == nil {
		return false
	}
	n, err := strconv.ParseFloat(strings.NewReplacer("$", "", ",", "", " ", "").Replace(said), 64)
	return err == nil && n == *figure
}

// AdBadgeBlurbText is how an ad held only as a snippet reads.
const AdBadgeBlurbText = "ad summary only"

const (
	fieldBadgeNoSponsor   = "no sponsorship"
	fieldBadgeSponsors    = "sponsors visa"
	fieldBadgeContractFit = "contract fits visa cap"
)

// AdBadgeTone is how a badge reads: a blocker against the visa, a fit with it, or a
// neutral note about the ad.
type AdBadgeTone int

const (
	AdBadgeBlock AdBadgeTone = iota
	AdBadgeOK
	AdBadgeNote
)

// AdBadge is a short word on what the ad says that matters.
type AdBadge struct {
	Text string
	Tone AdBadgeTone
}

// AdBadges are a Lead's or Draft's badges against the Owner's visa, blockers first, then
// what fits it, then notes about the ad: a narrow row cuts from the right, so it drops the
// least important.
func AdBadges(a store.Application, visa store.Visa) []AdBadge {
	if !a.Unsent() {
		return nil
	}
	var out []AdBadge
	if limit := visa.MaxContractMonths; limit > 0 && a.TermMonths != nil {
		if *a.TermMonths <= limit {
			out = append(out, AdBadge{fieldBadgeContractFit, AdBadgeOK})
		} else {
			// "12-mo contract > 6-mo visa cap"
			out = append(out, AdBadge{fmt.Sprintf("%d-mo contract > %d-mo visa cap", *a.TermMonths, limit), AdBadgeBlock})
		}
	}
	if visa.NeedsSponsorship {
		switch a.Sponsorship {
		case store.SponsorshipNotOffered:
			out = append(out, AdBadge{fieldBadgeNoSponsor, AdBadgeBlock})
		case store.SponsorshipOffered:
			out = append(out, AdBadge{fieldBadgeSponsors, AdBadgeOK})
		}
	}
	if a.JDCompleteness == store.JDBlurb {
		out = append(out, AdBadge{AdBadgeBlurbText, AdBadgeNote})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Tone < out[j].Tone })
	return out
}
