package mcp_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// A save while another program keeps changing the same file is refused as the conflict it is,
// so the client knows to read the file and try again.
func TestASaveWhileAnotherProgramChangesTheFileIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses to rename over a file that is open, which is another failure")
	}
	for _, c := range replacing[:3] {
		t.Run(c.tool, func(t *testing.T) {
			session, root := replacingCopy(t)
			file := filepath.Join(root, c.file)
			put(t, file, owners)
			stop, done := make(chan struct{}), make(chan struct{})
			stopped := sync.OnceFunc(func() {
				close(stop)
				<-done
			})
			defer stopped()
			go func() {
				defer close(done)
				for i := 0; ; i++ {
					select {
					case <-stop:
						return
					default:
					}
					if os.WriteFile(file+".other", []byte("theirs "+strconv.Itoa(i)+"\n"), 0o600) == nil {
						_ = os.Rename(file+".other", file)
					}
				}
			}()
			// A save can slip between two of the other program's, so try until one does not.
			const tries = 500
			for i := range tries {
				result := callTool(t, session, c.tool, c.args("Draft "+strconv.Itoa(i)+".\n"))
				if !result.IsError {
					continue
				}
				if got := failureOf(t, result); got.Code != mcp.Refused || !strings.Contains(got.Message, "read it again") {
					t.Errorf("%+v, want a refusal that says to read it again", got)
				}
				stopped()
				if b, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(b), "theirs ") {
					t.Errorf("%s = %q, %v, want the other program's text", c.file, b, err)
				}
				return
			}
			t.Fatalf("%d saves met no change", tries)
		})
	}
}
