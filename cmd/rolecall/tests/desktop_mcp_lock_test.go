package main_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The Desktop app and an AI client's `rolecall mcp` are open on one Workspace, as Owners use
// them. While a third program has the lock, neither writes. Then both write at the same time,
// without a break, and every change is there at the end.
func TestTheDesktopAppAndMCPWriteAtTheSameTime(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
	workspace := legacyWorkspace(t)
	owner, err := store.OpenWorkspace(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	testenv.AllowGuardrails(t, owner)
	want, err := owner.Tracks()
	if err != nil {
		t.Fatal(err)
	}

	desktop := openPipe(t, workspace)
	token := desktop.pageToken()
	home := t.TempDir()
	server := exec.Command(buildNoGUIRolecall(t), "mcp", "--dir", workspace)
	server.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home)
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).
		Connect(t.Context(), &sdk.CommandTransport{Command: server}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// Each adds a Track, and returns once told that it was saved.
	add := map[string]func(name string) error{
		"Desktop": func(name string) error {
			for {
				res, err := desktop.client.Do(desktop.post("/settings/track/add", token, url.Values{"name": {name}}))
				if err != nil {
					return err
				}
				text, err := io.ReadAll(res.Body)
				res.Body.Close()
				switch {
				case err != nil:
					return err
				case strings.Contains(string(text), "Your settings changed while this was saving. Try again."):
					// The page read the Tracks before MCP added one, and is told so.
				case res.StatusCode != http.StatusOK || !strings.Contains(string(text), "Added Track "+name):
					return fmt.Errorf("status %d: %s", res.StatusCode, text)
				default:
					return nil
				}
			}
		},
		"MCP": func(name string) error {
			result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "create_track", Arguments: map[string]any{"name": name}})
			if err == nil && result.IsError {
				text, _ := result.Content[0].(*sdk.TextContent)
				err = fmt.Errorf("create_track: %+v", text)
			}
			return err
		},
	}

	const rounds = 10
	_, release := holdLock(t, workspace)
	first := make(chan string, len(add))
	var writing sync.WaitGroup
	for program, addTrack := range add {
		for n := range rounds {
			want = append(want, fmt.Sprintf("%s %d", program, n))
		}
		writing.Go(func() {
			for n := range rounds {
				if err := addTrack(fmt.Sprintf("%s %d", program, n)); err != nil {
					t.Errorf("%s, change %d: %v", program, n, err)
				}
				if n == 0 {
					first <- program
				}
			}
		})
	}
	select {
	case program := <-first:
		t.Errorf("%s did not wait for the program that had the lock", program)
	case <-time.After(time.Second):
	}
	release()
	writing.Wait()

	got, err := owner.Tracks()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("Tracks = %v, want %v", got, want)
	}
}
