package screens

import (
	"context"
	"html/template"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type stubHost struct{}

func (stubHost) PickFolder(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}
func (stubHost) Reveal(...string) error     { return nil }
func (stubHost) OpenExternal(string) error  { return nil }
func (stubHost) SetAppearance(string) error { return nil }
func (stubHost) Reload() error              { return nil }
func (stubHost) ConfirmEditor(context.Context, string) (bool, error) {
	return false, nil
}

func TestWithHostAndHasHostDetection(t *testing.T) {
	var def config
	if def.host != nil {
		t.Fatal("default config has a non-nil host")
	}

	var explicitNil config
	WithHost(nil)(&explicitNil)
	if explicitNil.host != nil {
		t.Fatal("WithHost(nil) set a non-nil host")
	}

	stub := &stubHost{}
	var withHost config
	WithHost(stub)(&withHost)
	if withHost.host != stub {
		t.Fatalf("WithHost did not wire host: got %#v, want %#v", withHost.host, stub)
	}

	cases := []struct {
		name string
		host Host
		want bool
		tag  string
	}{
		{name: "without host", host: nil, want: false, tag: "mode:browser"},
		{name: "with host", host: stub, want: true, tag: "mode:native"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &app{workspace: &store.Store{}, host: tc.host}
			if got := a.hasHost(); got != tc.want {
				t.Fatalf("hasHost() = %v, want %v", got, tc.want)
			}

			tpl := a.parse()
			template.Must(tpl.New("probe").Parse(`{{define "content"}}{{if hasHost}}mode:native{{else}}mode:browser{{end}}{{end}}`))
			template.Must(tpl.New("frag").Parse(`{{if hasHost}}mode:native{{else}}mode:browser{{end}}`))

			full := httptest.NewRecorder()
			a.render(full, tpl, todayScreen, nil)
			if full.Code != 200 {
				t.Fatalf("render status = %d: %s", full.Code, full.Body)
			}
			if !strings.Contains(full.Body.String(), tc.tag) {
				t.Errorf("full page did not contain %q", tc.tag)
			}

			frag := httptest.NewRecorder()
			draw(frag, tpl, "frag", nil)
			if frag.Code != 200 {
				t.Fatalf("draw status = %d: %s", frag.Code, frag.Body)
			}
			if got := frag.Body.String(); got != tc.tag {
				t.Errorf("fragment = %q, want %q", got, tc.tag)
			}
		})
	}
}
