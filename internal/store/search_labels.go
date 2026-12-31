package store

import (
	"strconv"
	"strings"
)

// SplitPlaces turns a comma-separated answer into its list, dropping blanks. It is how the
// Settings screen reads Places, a Source's Targets and any other comma list.
func SplitPlaces(s string) []string {
	var places []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			places = append(places, p)
		}
	}
	return places
}

// RuleText is a Search rule as the Owner types it: "" while unset.
func RuleText(r SearchRules, key string) string {
	if !r.Set[key] {
		return ""
	}
	switch key {
	case RuleMaxPostingAge:
		return strconv.Itoa(r.MaxPostingAgeDays)
	case RuleExpiryWarning:
		return strconv.Itoa(r.ExpiryWarningDays)
	case RuleMaxContract:
		return strconv.Itoa(r.MaxContractMonths)
	case RuleMaxApplicants:
		return FormatApplicantCaps(r.MaxApplicants)
	case RuleAmbiguousLabels:
		return FormatAgeLabels(r.AmbiguousAgeLabels)
	case RuleExcludeTitles:
		return FormatTitleExcludes(r.ExcludeTitles)
	}
	return ""
}

// VisaText is a visa row as the Owner types it: "" while unset, "true" or "false" for
// sponsorship.
func VisaText(v Visa, key string) string {
	if !v.Set[key] {
		return ""
	}
	if key == VisaNeedsSponsorship {
		return strconv.FormatBool(v.NeedsSponsorship)
	}
	return strconv.Itoa(v.MaxContractMonths)
}
