//go:build windows

package infra

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Lock is an advisory lock that prevents concurrent mutating runs.
// On Windows it uses LockFileEx (whole-file, exclusive, non-blocking)
// as the equivalent of POSIX flock: the OS releases it automatically
// when the process exits, so there is no stale-lock cleanup needed.
type Lock struct {
	f *os.File
}

// Acquire takes an exclusive non-blocking lock, retrying until timeout.
func Acquire(path string, timeout time.Duration) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}
	h := windows.Handle(f.Fd())
	deadline := time.Now().Add(timeout)
	for {
		overlapped := &windows.Overlapped{}
		err = windows.LockFileEx(
			h,
			windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
			0, 0, 0, overlapped,
		)
		if err == nil {
			_ = f.Truncate(0)
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			// Best effort: reset file offset so the PID write is at 0 on unlock.
			_, _ = f.Seek(0, 0)
			return &Lock{f: f}, nil
		}
		if !isLockContended(err) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if timeout <= 0 || time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("another soit run holds %s (try again or increase --lock-timeout)", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func isLockContended(err error) bool {
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCKED) ||
		errors.Is(err, windows.ERROR_BUSY)
}

// Release unlocks and closes the lock file.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	h := windows.Handle(l.f.Fd())
	overlapped := &windows.Overlapped{}
	// Unlock before close; closing without unlock also releases the lock,
	// but explicit unlock keeps the semantics identical to the unix version.
	_ = windows.UnlockFileEx(h, 0, 0, 0, overlapped)
	cerr := l.f.Close()
	l.f = nil
	return cerr
}
