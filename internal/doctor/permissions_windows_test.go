package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// Doctor agrees with what opening a Workspace does: the administrators are not others.
func TestWindowsDoctorReportsOthersButNotAdministrators(t *testing.T) {
	root := t.TempDir()
	list := "D:P(A;OICI;FA;;;" + testenv.Me(t) + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	testenv.SetAccess(t, root, list)
	if err := os.WriteFile(filepath.Join(root, "resume.md"), []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 0 {
		t.Errorf("warnings = %q, %v", warnings, err)
	}
	testenv.SetAccess(t, root, list+"(A;OICI;FR;;;BU)")
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], root) {
		t.Errorf("warnings = %q, %v; want the folder that Users can read", warnings, err)
	}
	if fixed, err := Fix(root); err != nil || fixed != 1 {
		t.Errorf("fixed %d, %v", fixed, err)
	}
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 0 {
		t.Errorf("after the fix: %q, %v", warnings, err)
	}
}

// .rolecall-fetched/ is hidden, and a file moved into it keeps the access list it had.
func TestWindowsDoctorChecksAndFixesFetchedAds(t *testing.T) {
	root := t.TempDir()
	me := testenv.Me(t)
	testenv.SetAccess(t, root, "D:P(A;OICI;FA;;;"+me+")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	ad := filepath.Join(root, store.FetchedAdsDir, "ad")
	if err := errors.Join(os.Mkdir(filepath.Dir(ad), 0o700), os.WriteFile(ad, []byte("fictional"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 0 {
		t.Errorf("warnings = %q, %v", warnings, err)
	}
	testenv.SetAccess(t, ad, "D:P(A;;FA;;;"+me+")(A;;FA;;;SY)(A;;FR;;;BU)")
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], ad) {
		t.Errorf("warnings = %q, %v; want the ad that Users can read", warnings, err)
	}
	if fixed, err := Fix(root); err != nil || fixed != 1 {
		t.Errorf("fixed %d, %v", fixed, err)
	}
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 0 {
		t.Errorf("after the fix: %q, %v", warnings, err)
	}
}
