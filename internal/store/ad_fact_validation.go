package store

// CheckFact reports why value cannot be written under an ad-fact or salary key of
// meta.yml, by the reader's own rules, so a form can refuse it before anything is written.
// A key that is neither is never refused.
func CheckFact(key, value string) error {
	var a Application
	if handled, err := a.readAdFact(key, value); handled {
		return err
	}
	_, err := a.readSalary(key, value)
	return err
}
