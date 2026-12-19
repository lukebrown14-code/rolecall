package desktop

import "testing"

func TestNormalizeAppearance(t *testing.T) {
	for in, want := range map[string]string{
		"dark": AppearanceDark, " Light ": AppearanceLight, "system": AppearanceSystem,
		"": AppearanceSystem, "blue": AppearanceSystem,
	} {
		if got := NormalizeAppearance(in); got != want {
			t.Errorf("NormalizeAppearance(%q) = %q, want %q", in, got, want)
		}
	}
}
