//go:build !windows

package infra

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

// Lock is an advisory flock that prevents concurrent mutating runs.
type Lock struct {
	f *os.File
}

// Acquire takes an exclusive non-blocking lock, retrying until timeout.
func Acquire(path string, timeout time.Duration) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}
	deadline := time.Now().Add(timeout)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			_ = f.Truncate(0)
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			return &Lock{f: f}, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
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

func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	cerr := l.f.Close()
	l.f = nil
	if err != nil {
		return err
	}
	return cerr
}
