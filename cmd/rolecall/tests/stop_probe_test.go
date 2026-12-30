package main_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// Temporary, to find why a paused child did not stop on macOS (#519). The next commit removes it.
func TestProbeStoppingAPausedChild(t *testing.T) {
	if runtime.GOOS == "windows" || (runtime.GOOS != "darwin" && os.Getenv("ROLECALL_TEST_PROBE") == "") {
		t.Skip("macOS only")
	}
	for _, order := range []string{"interrupt then continue", "continue then interrupt", "no pause"} {
		failed := 0
		for round := 0; round < 25 && failed < 2; round++ {
			ok := t.Run(fmt.Sprintf("%s/%d", order, round), func(t *testing.T) {
				p := openBrowser(t, legacyWorkspace(t))
				time.Sleep(100 * time.Millisecond)
				if order != "no pause" {
					p.signal("STOP")
					time.Sleep(20 * time.Millisecond)
				}
				if order == "continue then interrupt" {
					p.signal("CONT")
				}
				if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
					t.Error(err)
				}
				if order == "interrupt then continue" {
					p.signal("CONT")
				}
				asked := time.Now()
				select {
				case <-p.exited:
					t.Logf("PROBE %s: %v", order, time.Since(asked))
				case <-time.After(12 * time.Second):
					t.Errorf("PROBE %s: stuck: %s", order, p.goroutines())
				}
			})
			if !ok {
				failed++
			}
		}
		t.Logf("PROBE %s: %d stuck", order, failed)
	}
	t.Error("PROBE done; failing so that the log is kept")
}
