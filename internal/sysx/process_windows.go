package sysx

import (
	"fmt"
	"math"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// watchProcess opens the process with SYNCHRONIZE access; the open handle
// keeps its PID from being reused while the watch lasts (design 0011 D8).
// It decides nothing: openHandleWatch and handleWatch do.
func watchProcess(pid int) (ProcessWatch, error) {
	if pid > math.MaxUint32 {
		return nil, fmt.Errorf("watch process: invalid pid %d", pid)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return nil, fmt.Errorf("watch process %d: %w", pid, os.NewSyscallError("OpenProcess", err))
	}
	w, err := openHandleWatch(pid, uintptr(h), waitHandle, closeHandle)
	if err != nil {
		return nil, err
	}
	return &lockedWatch{w: w}, nil
}

// waitHandle is WaitForSingleObject.
func waitHandle(h uintptr, ms uint32) (uint32, error) {
	return windows.WaitForSingleObject(windows.Handle(h), ms)
}

// closeHandle is CloseHandle.
func closeHandle(h uintptr) error { return windows.CloseHandle(windows.Handle(h)) }

// lockedWatch serializes the calls of a handleWatch.
type lockedWatch struct {
	mu sync.Mutex
	w  *handleWatch
}

func (l *lockedWatch) Wait(timeout time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Wait(timeout)
}

func (l *lockedWatch) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Close()
}
