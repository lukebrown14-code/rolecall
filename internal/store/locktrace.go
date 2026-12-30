package store

import (
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

var traceTries, traceLongestPause atomic.Int64

// trace writes a line for anything that took at least ROLECALL_LOCKTRACE milliseconds.
func trace(took time.Duration, format string, args ...any) {
	least, err := strconv.Atoi(os.Getenv("ROLECALL_LOCKTRACE"))
	if err != nil || took < time.Duration(least)*time.Millisecond {
		return
	}
	fmt.Fprintf(os.Stderr, "LT pid=%d at=%d took=%d "+format+"\n",
		append([]any{os.Getpid(), time.Now().UnixMicro(), took.Microseconds()}, args...)...)
}
