package sweep

import "testing"

// ReadAdPageForTests is the text of a page and what it states about its ad, under the keys
// new-job.py used, so a test can hold the reader to the script's recorded results. It
// panics outside a test binary.
func ReadAdPageForTests(page string, ats bool) (string, map[string]string) {
	mustBeTesting("ReadAdPageForTests")
	text, f := readAdPage(page, ats)
	return text, map[string]string{"role": f.role, "company": f.company, "description": f.description,
		"salary": f.salary, "closes": f.closes, "posted": f.posted, "type": f.employment}
}

// TextFactsForTests is what an ad's words alone state, under the keys new-job.py used. It
// panics outside a test binary.
func TextFactsForTests(role, text string) map[string]string {
	mustBeTesting("TextFactsForTests")
	return map[string]string{"salary": statedPay(text), "closes": closingDate(text),
		"type": statedType(text), "seniority": seniority(role, text)}
}

func mustBeTesting(name string) {
	if !testing.Testing() {
		panic("sweep: " + name + " called outside a test")
	}
}
