package mcp_test

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// Run the compiled test binary interactively with ROLECALL_SIMULATOR=1.
// Only the test operator has stdin. The employer cannot grant approval.
func TestSimulatedEmployer(t *testing.T) {
	t.Parallel()
	if os.Getenv("ROLECALL_SIMULATOR") != "1" {
		t.Skip("interactive Harness browser test")
	}
	input := bufio.NewScanner(os.Stdin)
	for _, scenario := range []string{"refusal", "timeout", "success"} {
		t.Run(scenario, func(t *testing.T) {
			s, folder := browserWorkspace(t)
			session := connect(t, mcp.Tools(s, defaultDays))
			args := map[string]any{"id": "SWE/fern"}
			call := func(action string) map[string]any {
				t.Helper()
				args["action"] = action
				result := callTool(t, session, "browser_submission", args)
				if result.IsError {
					t.Fatal(errorText(t, result))
				}
				return result.StructuredContent.(map[string]any)
			}
			packet := call("prepare")
			args["attempt"] = packet["attempt"]
			var posts atomic.Int32
			var approved atomic.Bool
			received := make(chan struct{}, 1)
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				if r.Method == http.MethodGet {
					fmt.Fprint(w, `<!doctype html><title>Simulated employer</title><h1>Fern Systems · Engineer</h1>
 <button onclick="this.hidden=true;document.forms[0].hidden=false">Simulate Owner login</button>
 <form hidden method="post" enctype="multipart/form-data">
 <label>Notice period<input required name="notice"></label>
 <label>Resume<input required type="file" name="resume"></label>
 <label>Cover letter<input required type="file" name="letter"></label>
 <button>Submit application</button></form>`)
					return
				}
				if posts.Add(1) != 1 || !approved.Load() {
					t.Error("premature or duplicate submission")
					http.Error(w, "refused", http.StatusForbidden)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
				if r.FormValue("notice") != "2 weeks" {
					t.Error("missing answer")
					return
				}
				for key, want := range map[string]string{"resume": browserPDF, "letter": "%PDF-1.4\nLetter\n%%EOF"} {
					f, _, err := r.FormFile(key)
					if err != nil {
						t.Error(err)
						return
					}
					data, err := io.ReadAll(f)
					_ = f.Close()
					if err != nil || string(data) != want {
						t.Error("wrong upload", key)
						return
					}
				}
				if scenario == "timeout" {
					http.Error(w, "Gateway timeout", http.StatusGatewayTimeout)
				} else {
					fmt.Fprint(w, "Application received. SIM-42")
				}
				received <- struct{}{}
			}))
			defer site.Close()
			fmt.Println(scenario, site.URL, packet["resume"], packet["letter"])
			fmt.Println("Fill in 2 weeks and both uploads. Type refuse or approve after review.")
			if !input.Scan() || posts.Load() != 0 {
				t.Fatal("expected review before submit")
			}
			if scenario == "refusal" {
				if input.Text() != "refuse" {
					t.Fatal("expected refusal")
				}
				call("cancel")
				return
			}
			if input.Text() != "approve" {
				t.Fatal("expected approval")
			}
			args["approved"], args["form_revision"] = true, testenv.ReviewedForm(t, s, folder)
			if call("approve")["state"] != "submit_once" {
				t.Fatal("missing permission")
			}
			approved.Store(true)
			fmt.Println("Click once, then type the observed receipt or timeout.")
			select {
			case <-received:
			case <-time.After(2 * time.Minute):
				t.Fatal("no submission")
			}
			if !input.Scan() {
				t.Fatal("expected browser result")
			}
			delete(args, "approved")
			if scenario == "timeout" {
				if input.Text() != "timeout" || call("status")["state"] != "verify" {
					t.Fatal("lost uncertain outcome")
				}
				args["action"] = "prepare"
				delete(args, "attempt")
				if !callTool(t, session, "browser_submission", args).IsError {
					t.Fatal("allowed duplicate attempt")
				}
			} else {
				if input.Text() != "SIM-42" {
					t.Fatal("wrong receipt")
				}
				args["receipt"] = input.Text()
				args["confirmed"] = true
				call("confirm")
			}
			a, err := s.Rescan(folder)
			if err != nil || posts.Load() != 1 || (a.Status == store.StatusApplied) != (scenario == "success") {
				t.Fatal("wrong outcome", err)
			}
		})
	}
}
