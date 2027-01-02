package store

import (
	"fmt"
	"slices"
)

// The meta.yml keys that record what the Owner told the employer they expect to be paid,
// and what the employer offered.
const (
	keySalaryExpected = "salary_expected"
	keySalaryBasis    = "salary_basis"
	keySalaryStatedAs = "salary_stated_as"
	keyOfferPay       = "offer_pay"
)

// Named salary_basis values: base pay, or including superannuation.
const (
	SalaryBase      = "base"
	SalaryInclSuper = "incl_super"
)

// SalaryBases are the values salary_basis takes.
var SalaryBases = []string{SalaryBase, SalaryInclSuper}

// SalaryExpectation is the expected salary the Owner gave on one Application, and the pay then
// offered. The ad's own
// pay is AdFacts. Empty means unknown.
type SalaryExpectation struct {
	SalaryExpected *float64
	SalaryBasis    string
	// SalaryStatedAs is exactly what was typed or picked, such as a range from a list.
	SalaryStatedAs string
	// OfferPay is what the employer offered, in the ad's pay unit and currency, or a year when it
	// gives no unit.
	OfferPay *float64
}

// readSalary parses one salary key into a. handled is false for any other key.
func (a *Application) readSalary(k, v string) (handled bool, err error) {
	s := &a.SalaryExpectation
	switch k {
	case keySalaryExpected:
		return true, setNumber(&s.SalaryExpected, k, v)
	case keySalaryBasis:
		if v != "" && !slices.Contains(SalaryBases, v) {
			return true, fmt.Errorf("invalid %s", k)
		}
		s.SalaryBasis = v
	case keyOfferPay:
		if err := setNumber(&s.OfferPay, k, v); err != nil {
			return true, err
		}
		if s.OfferPay != nil && *s.OfferPay == 0 {
			return true, fmt.Errorf("invalid %s", k)
		}
	case keySalaryStatedAs:
		s.SalaryStatedAs = DisplayText(v)
	default:
		return false, nil
	}
	return true, nil
}
