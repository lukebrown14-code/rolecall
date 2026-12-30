package pipe

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestPickerWaitsPastTheReplyLimit(t *testing.T) {
	in, send := io.Pipe()
	out, receive := io.Pipe()
	defer send.Close()
	defer out.Close()
	p := New(in, receive)
	p.replyTimeout = 30 * time.Millisecond
	lines := bufio.NewReader(out)

	short := make(chan error, 1)
	go func() { short <- p.OpenExternal("https://example.test/role") }()
	if _, err := lines.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := <-short; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unanswered link: %v, want timeout", err)
	}

	picked := make(chan error, 1)
	go func() {
		_, ok, err := p.PickFolder(t.Context(), "Choose a folder", "")
		if ok && err == nil {
			err = errors.New("the cancelled picker returned a path")
		}
		picked <- err
	}()
	if line, err := lines.ReadString('\n'); err != nil || !strings.Contains(line, "pick_folder") {
		t.Fatalf("picker request: %q, %v", line, err)
	}
	select {
	case err := <-picked:
		t.Fatalf("picker stopped waiting: %v", err)
	case <-time.After(3 * p.replyTimeout):
	}
	if _, err := io.WriteString(send, "{\"type\":\"reply\",\"id\":2}\n"); err != nil {
		t.Fatal(err)
	}
	if err := <-picked; err != nil {
		t.Fatal(err)
	}
}
