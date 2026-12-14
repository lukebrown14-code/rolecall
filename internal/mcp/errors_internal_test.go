package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/app"
)

// An Application another program moved between a tool's read and its write is refused as a
// conflict is: the client is told to read it again. Only a race reaches this from a tool.
func TestAChangedApplicationIsRefused(t *testing.T) {
	e := toError(fmt.Errorf("move: %w", &app.ChangedError{Folder: "/workspace/jobs/SWE/role", Status: "Applied"}))
	if e.Code != Refused || e.Path != "/workspace/jobs/SWE/role" || !strings.Contains(e.Reason, "Read the Application again") {
		t.Fatalf("%+v", e)
	}
}
