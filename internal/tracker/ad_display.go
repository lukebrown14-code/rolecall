package tracker

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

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

// BriefPay is the pay in few enough words for a column: "$160k to $180k" a year, or
// "$1,000 to $1,150 a day".
func BriefPay(f store.AdFacts) string { return payWords(f, true) }

// FullPay is the same pay to the dollar, and says that a yearly one is: "$160,000 to $180,000 a
// year".
func FullPay(f store.AdFacts) string { return payWords(f, false) }

func payWords(f store.AdFacts, brief bool) string {
	if f.PayMin == nil {
		return ""
	}
	sign := "$"
	if f.Currency != "" && f.Currency != "AUD" {
		sign = f.Currency + " "
	}
	yearly := f.PayUnit == store.PayYear || f.PayUnit == ""
	amount := func(v float64) string {
		if brief && yearly && v >= thousand {
			return sign + strconv.Itoa(store.RoundThousands(v)) + "k"
		}
		return sign + fieldMoney(v)
	}
	out := amount(*f.PayMin)
	if f.PayMax != nil && amount(*f.PayMax) != out {
		out += " to " + amount(*f.PayMax)
	}
	if yearly && brief {
		return out
	}
	if yearly {
		return out + " a year"
	}
	if f.PayUnit == store.PayHour {
		return out + " an hour"
	}
	return out + " a " + f.PayUnit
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

// AdBadgeBlurbText is how an ad held only as a snippet reads.
const AdBadgeBlurbText = "ad summary only"
