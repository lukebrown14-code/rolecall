package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/documents"
)

// A build that waits for its turn stops waiting when its call is cancelled.
func TestBuildSlotsAreLimitedAndGiveUpWhenCancelled(t *testing.T) {
	slots := make(buildSlots, maxBuilds)
	var releases []func()
	for range maxBuilds {
		release, err := slots.take(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := slots.take(ctx); !errors.Is(err, errBuildCancelled) {
		t.Errorf("one build too many = %v, want it cancelled while it waited", err)
	}
	releases[0]()
	if _, err := slots.take(t.Context()); err != nil {
		t.Errorf("a slot given back was not taken: %v", err)
	}
}

// However a build was stopped, a cancelled one says so and not that something is broken.
func TestACancelledBuildIsNotAToolFailure(t *testing.T) {
	stopped := fmt.Errorf("typst was stopped: %w", context.Canceled)
	for name, failure := range map[string]*documents.Failure{
		"in a program":          {Kind: documents.ExternalFailed, Message: "typst was stopped", Err: stopped},
		"with the tool's words": {Kind: documents.ExternalFailed, Message: "typst was stopped", Detail: "error", Err: stopped},
		"in the link check":     {Kind: documents.ExternalFailed, Message: "the link check was stopped", Err: context.Canceled},
		"while it waited":       {Kind: documents.ExternalFailed, Message: "cancelled", Err: context.Canceled},
	} {
		got := toError(buildError("", failure))
		if got.Code != ExternalFailed || !strings.Contains(got.Reason, "cancelled") || strings.Contains(got.Reason, "doctor") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
