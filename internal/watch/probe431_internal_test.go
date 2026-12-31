package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestProbe431(t *testing.T) {
	for _, load := range []int{0, 4 * runtime.NumCPU()} {
		t.Run(fmt.Sprintf("load-%d", load), func(t *testing.T) { probe431(t, load) })
	}
}

func probe431(t *testing.T, load int) {
	stop := make(chan struct{})
	defer close(stop)
	for range load {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					runtime.KeepAlive(load)
				}
			}
		}()
	}
	jobs := filepath.Join(t.TempDir(), "jobs")
	track := filepath.Join(jobs, "SWE")
	if err := os.MkdirAll(track, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := Start(jobs, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	reported := func(dir string, limit time.Duration) bool {
		end := time.After(limit)
		for {
			select {
			case b := <-w.Batches():
				if slices.Contains(b.Folders, dir) {
					return true
				}
			case <-end:
				return false
			}
		}
	}
	lost, tried := 0, 0
	for begin := time.Now(); time.Since(begin) < 60*time.Second && lost < 10; tried++ {
		dir := filepath.Join(track, fmt.Sprintf("fresh-%05d", tried))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if !reported(dir, 10*time.Second) {
			t.Errorf("folder %d itself never reported", tried)
			continue
		}
		for reported(dir, 15*time.Millisecond) {
		}
		if err := os.WriteFile(filepath.Join(dir, "resume.md"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !reported(dir, 3*time.Second) {
			lost++
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("PROBE load=%d lost=%d of %d", load, lost, tried)
	if lost > 0 {
		t.Fail()
	}
}
