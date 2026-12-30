package store

import (
	"errors"
	"math/rand/v2"
	"time"

	"golang.org/x/sys/windows"
)

// inUseFor is how long an action on a file is tried again while something has it open.
const inUseFor = 2 * time.Second

// whileInUse runs op again, for at most inUseFor, while Windows refuses it because the file is
// open elsewhere: readers here take no lock, and nor do antivirus programs. Windows then
// renames nothing onto the file and does not remove it, and one already removed keeps its name,
// which nothing can look at or take, until it is closed. A refused op has changed nothing.
// One that is still refused returns its last error.
func whileInUse(op func() error) error {
	end, pause := time.Now().Add(inUseFor), time.Millisecond
	began, tries := time.Now(), 0
	defer func() {
		if tries > 1 {
			trace(time.Since(began), "inuse tries=%d", tries)
		}
	}()
	for {
		tries++
		err := op()
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || time.Now().After(end) {
			return err
		}
		time.Sleep(pause + rand.N(pause)) // uneven, so as not to keep step with a reader
		pause = min(2*pause, 50*time.Millisecond)
	}
}
