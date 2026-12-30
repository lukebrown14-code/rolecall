package store_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestWindowsPDFName(t *testing.T) {
	for _, tc := range []struct{ original, want string }{
		{"Résumé 履歴書 Resume.pdf", "Résumé 履歴書 Resume.pdf"},
		{`Alex "Al" Quinn Resume Acme Product Manager: Growth.pdf`, "Alex 'Al' Quinn Resume Acme Product Manager - Growth.pdf"},
		{`Engineer | Platform <ops> / remote\EU?*.pdf`, "Engineer - Platform - ops - remote - EU.pdf"},
		{"100% Remote.pdf", "100% Remote.pdf"},
		{"Engineer %7C Platform.pdf", "Engineer %7C Platform.pdf"},
		{"Engineer  --  Platform.pdf", "Engineer  --  Platform.pdf"},
		{"Engineer -- | - Platform.pdf", "Engineer - Platform.pdf"},
		{"Senior Engineer? - .pdf", "Senior Engineer.pdf"},
		{"Senior Engineer?.-.pdf", "Senior Engineer.pdf"},
		{"Senior Engineer.pdf. ", "Senior Engineer.pdf"},
		{"Line\n Break\x00.pdf", "Line Break.pdf"},
		{"Résumé. .pdf", "Résumé.pdf"},
		{"CON.pdf", "CON_.pdf"},
		{"NUL .report.pdf", "NUL_ .report.pdf"},
		{"COM¹.pdf", "COM¹_.pdf"},
		{"? : *.pdf", "Document.pdf"},
		{"Alex Quinn Resume ? |.pdf", "Alex Quinn Resume.pdf"},
		{"Alex Quinn ? | Cover Letter.pdf", "Alex Quinn - Cover Letter.pdf"},
	} {
		if got := store.WindowsPDFName(tc.original); got != tc.want {
			t.Errorf("WindowsPDFName(%q) = %q, want %q", tc.original, got, tc.want)
		}
	}
}
