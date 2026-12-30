package store_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestWindowsPDFName(t *testing.T) {
	for _, tc := range []struct{ original, want string }{
		{"Résumé 履歴書 Resume.pdf", "Résumé 履歴書 Resume.pdf"},
		{`Alex "Al" Quinn Resume Acme Product Manager: Growth.pdf`, "Alex %22Al%22 Quinn Resume Acme Product Manager%3A Growth.pdf"},
		{`Engineer | Platform <ops> / remote\EU?*.pdf`, "Engineer %7C Platform %3Cops%3E %2F remote%5CEU%3F%2A.pdf"},
		{"Engineer %7C Platform.pdf", "Engineer %257C Platform.pdf"},
		{"Engineer | Platform.pdf", "Engineer %7C Platform.pdf"},
		{"Engineer - Platform.pdf", "Engineer - Platform.pdf"},
		{"Line\nBreak\x00.pdf", "Line%0ABreak%00.pdf"},
		{"Résumé. .pdf", "Résumé%2E%20.pdf"},
		{"CON.pdf", "%43ON.pdf"},
		{"NUL .report.pdf", "%4EUL .report.pdf"},
		{"COM¹.pdf", "%43OM¹.pdf"},
	} {
		if got := store.WindowsPDFName(tc.original); got != tc.want {
			t.Errorf("WindowsPDFName(%q) = %q, want %q", tc.original, got, tc.want)
		}
	}
}
