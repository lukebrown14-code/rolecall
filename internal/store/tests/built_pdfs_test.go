package store_test

import (
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestBuiltPDFsForAJobNamingTheOtherDocument(t *testing.T) {
	t.Parallel()
	resumes := []string{"Sam Resume Acme.pdf", "Sam Resume Cover Letter Writer.pdf", "Sam - Resume - Cover Letter Co.pdf"}
	letters := []string{"Sam Resume Writer Cover Letter.pdf", "Sam - Cover Letter - Resume Writer.pdf"}
	a := store.Application{PDFs: slices.Concat(resumes, letters)}
	if got := a.BuiltPDFs(store.AttachedResume); !slices.Equal(got, resumes) {
		t.Errorf("resumes = %q", got)
	}
	if got := a.BuiltPDFs(store.AttachedCoverLetter); !slices.Equal(got, letters) {
		t.Errorf("letters = %q", got)
	}
}
