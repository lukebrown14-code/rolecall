package app

import "github.com/lukebrown14-code/rolecall/internal/store"

// DocumentCoverage is whether the Owner has a file to send for one needed Document.
type DocumentCoverage struct {
	Document string          // store.AttachedResume or store.AttachedCoverLetter
	Attached *store.Attached // the file the Owner attached, which counts first, or nil
	Built    bool            // its PDF is in out/, which counts when nothing is attached
}

// Covered reports that there is a file to send.
func (d DocumentCoverage) Covered() bool { return d.Attached != nil || d.Built }

// Coverage is how many of the Documents an Application needs have a file to send. It is not
// Ready, which only built PDFs make (SCHEMA.md): an Application can be covered and not Ready.
type Coverage struct {
	Documents []DocumentCoverage // those needed: the Resume and, unless it is Resume only, the Cover letter
	Have      int                // how many of them are covered
}

// Need is how many Documents are needed.
func (c Coverage) Need() int { return len(c.Documents) }

// CoverageOf works out a's Coverage from what the scan of its folder found.
func CoverageOf(a store.Application) Coverage {
	c := Coverage{Documents: []DocumentCoverage{{store.AttachedResume, a.AttachedResume, a.ResumeBuilt}}}
	if !a.ResumeOnly {
		c.Documents = append(c.Documents, DocumentCoverage{store.AttachedCoverLetter, a.AttachedCoverLetter, a.CoverLetterBuilt})
	}
	for _, d := range c.Documents {
		if d.Covered() {
			c.Have++
		}
	}
	return c
}
