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

// A parent that never closes an abandoned question holds the caller up for the reply limit, whether
// or not it still reads, and its late answer is ignored.
func TestAnAbandonedQuestionWaitsNoLongerThanTheReplyLimit(t *testing.T) {
	for _, reads := range []bool{true, false} {
		in, send := io.Pipe()
		out, receive := io.Pipe()
		p := New(in, receive)
		p.replyTimeout = 100 * time.Millisecond
		lines := bufio.NewReader(out)
		ctx, abandon := context.WithCancel(t.Context())
		type answer struct {
			approved bool
			err      error
		}
		done := make(chan answer, 1)
		go func() {
			approved, err := p.ConfirmEditor(ctx, "code", "")
			done <- answer{approved, err}
		}()
		if _, err := lines.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		left := time.Now()
		abandon()
		if reads {
			late := time.AfterFunc(5*time.Second, func() { _ = out.Close() })
			defer late.Stop()
			if line, err := lines.ReadString('\n'); err != nil || !strings.Contains(line, "cancel") {
				t.Fatalf("after the page went: %q, %v", line, err)
			}
		}
		select {
		case got := <-done:
			if took := time.Since(left); got.approved || !errors.Is(got.err, context.Canceled) || took < p.replyTimeout {
				t.Errorf("reads %v: %+v after %v", reads, got, took)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the wait never ended")
		}
		if reads {
			if _, err := io.WriteString(send, "{\"type\":\"reply\",\"id\":1,\"approved\":true}\n"); err != nil {
				t.Fatal(err)
			}
			if p.Err() != nil {
				t.Error("a late answer broke the pipe")
			}
		}
		_ = send.Close()
		_ = out.Close()
	}
}
