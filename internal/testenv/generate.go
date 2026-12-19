package testenv

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GenerateWorkspace copies the Workspace at base (examples/workspace) to a temporary folder
// with its Applications replaced by n generated ones, for benchmarks at a realistic size. The
// records are fictional and the same on every run: half Leads, the rest Drafts, Applied,
// Rejected and Dismissed, each with an ad and a Fit note, and from Draft on a Resume, Cover
// Letter, gaps note and two built PDFs. It returns the root of the legacy Workspace, which
// store.OpenWorkspace imports.
func GenerateWorkspace(tb testing.TB, base string, n int) string {
	tb.Helper()
	root := filepath.Join(tb.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(base)); err != nil {
		tb.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "jobs")); err != nil {
		tb.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(7, 7))
	words := strings.Fields("platform backend data systems tools fleet grid payments health freight security robotics media travel analytics")
	para := "We are looking for an engineer to design, build and run services with a small team. " +
		"You will own delivery end to end, write tests, review code and work with product. "
	files := map[string]string{
		"jd.md":           "# Role\n\n" + strings.Repeat(para, 22) + "\n",
		"fit.md":          "## Verdict\n\nGood\n\n## Gaps\n\n- Kubernetes at scale\n",
		"resume.md":       "# Casey Marlow\n\n## Key Skills\n\nGo, SQL, Linux\n\n## Experience\n\n" + strings.Repeat(para, 28) + "\n",
		"cover-letter.md": "Dear team,\n\n" + strings.Repeat(para, 10) + "\nRegards\n",
		"gaps.md":         "## Gaps\n\n- Kubernetes at scale\n- Team lead experience\n",
	}
	pdf := make([]byte, 16<<10)
	for i := range pdf {
		pdf[i] = byte(rng.Uint32())
	}
	pdf = append([]byte("%PDF-1.4\n"), pdf...)
	statuses := []string{"Lead", "Lead", "Lead", "Lead", "Lead", "Lead", "Lead", "Lead", "Lead", "Lead",
		"Draft", "Draft", "Draft", "Applied", "Applied", "Applied", "Applied", "Rejected", "Rejected", "Dismissed"}
	write := func(path string, data []byte) {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	for i := range n {
		track := "SWE"
		if i%3 == 0 {
			track = "Platform"
		}
		status := statuses[i%len(statuses)]
		word := words[rng.IntN(len(words))]
		dir := filepath.Join(root, "jobs", track, fmt.Sprintf("company-%05d-%s-engineer-2026-%02d-%02d", i, word, 1+i%9, 1+i%27))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			tb.Fatal(err)
		}
		log := []string{fmt.Sprintf("  - {status: Lead, at: 2026-%02d-%02dT09:00:00Z}", 1+i%9, 1+i%27)}
		sent := status == "Applied" || status == "Rejected"
		if status == "Draft" || sent {
			log = append(log, "  - {status: Draft, at: 2026-10-02T09:00:00Z}")
		}
		if sent {
			log = append(log, fmt.Sprintf("  - {status: Applied, at: 2026-10-%02dT09:00:00Z}", 3+i%20))
		}
		switch status {
		case "Rejected":
			log = append(log, fmt.Sprintf("  - {status: Rejected, at: 2026-11-%02dT09:00:00Z}", 1+i%20))
		case "Dismissed":
			log = append(log, "  - {status: Dismissed, at: 2026-10-05T09:00:00Z}")
		}
		meta := []string{"schema: 1", "title: " + strings.ToUpper(word[:1]) + word[1:] + " Engineer",
			fmt.Sprintf("company: Company %05d", i), "track: " + track,
			fmt.Sprintf("url: https://jobs.example.test/c%d/role", i),
			"fit: " + []string{"Strong", "Good", "Marginal", "Poor"}[rng.IntN(4)],
			`posted_label: "2d ago"`, fmt.Sprintf("applicants: %d", i%200), "source: linkedin",
			"employment_type: permanent", "pay_min: 120000", "pay_max: 150000", "pay_unit: year",
			"currency: AUD", "jd_completeness: full", "added_by: agent"}
		if status == "Rejected" {
			meta = append(meta, "close_reason: No response")
		}
		write(filepath.Join(dir, "meta.yml"), []byte(strings.Join(meta, "\n")+"\nstatus_log:\n"+strings.Join(log, "\n")+"\n"))
		write(filepath.Join(dir, "jd.md"), []byte(files["jd.md"]))
		write(filepath.Join(dir, "fit.md"), []byte(files["fit.md"]))
		if status == "Lead" || status == "Dismissed" {
			continue
		}
		for _, name := range []string{"resume.md", "cover-letter.md", "gaps.md"} {
			write(filepath.Join(dir, name), []byte(files[name]))
		}
		if err := os.Mkdir(filepath.Join(dir, "out"), 0o700); err != nil {
			tb.Fatal(err)
		}
		write(filepath.Join(dir, "out", "Casey Marlow Resume Company Engineer.pdf"), pdf)
		write(filepath.Join(dir, "out", "Casey Marlow Company Engineer Cover Letter.pdf"), pdf)
	}
	return root
}
