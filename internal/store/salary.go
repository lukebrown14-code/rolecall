package store

import (
	"fmt"
	"slices"
	"strconv"
)

// The meta.yml keys that record what the Owner told the employer they expect to be paid.
const (
	keySalaryExpected = "salary_expected"
	keySalaryBasis    = "salary_basis"
	keySalaryStatedAs = "salary_stated_as"
)

// Named salary_basis values: base pay, or including superannuation.
const (
	SalaryBase      = "base"
	SalaryInclSuper = "incl_super"
)

// SalaryBases are the values salary_basis takes.
var SalaryBases = []string{SalaryBase, SalaryInclSuper}

// SalaryExpectation is the expected salary the Owner gave on one Application. The ad's own
// pay is AdFacts. Empty means unknown.
type SalaryExpectation struct {
	SalaryExpected *float64
	SalaryBasis    string
	// SalaryStatedAs is exactly what was typed or picked, such as a range from a list.
	SalaryStatedAs string
}

// readSalary parses one salary key into a. handled is false for any other key.
func (a *Application) readSalary(k, v string) (handled bool, err error) {
	s := &a.SalaryExpectation
	switch k {
	case keySalaryExpected:
		if v == "" {
			return true, nil
		}
		if !numberPattern.MatchString(v) {
			return true, fmt.Errorf("invalid %s", k)
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return true, fmt.Errorf("invalid %s", k)
		}
		s.SalaryExpected = &f
	case keySalaryBasis:
		if v != "" && !slices.Contains(SalaryBases, v) {
			return true, fmt.Errorf("invalid %s", k)
		}
		s.SalaryBasis = v
	case keySalaryStatedAs:
		s.SalaryStatedAs = DisplayText(v)
	default:
		return false, nil
	}
	return true, nil
}
