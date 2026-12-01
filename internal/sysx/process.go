package sysx

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// ErrStillRunning is the error of ProcessWatch.Wait when the timeout passed
// before the process exited.
var ErrStillRunning = errors.New("process still running")

// ProcessWatch watches one process for its exit (design 0011 D8).
type ProcessWatch interface {
	// Wait waits up to timeout for the process to exit. It returns nil once
	// the process has exited, also on later calls, and an error that wraps
	// ErrStillRunning when the timeout passed first.
	Wait(timeout time.Duration) error
	// Close releases the watch.
	Close() error
}

// WatchProcess opens a watch on the running process pid. cuttle stop opens
// it before it sends the stop request, so that a process that reuses the
// PID after the exit is never mistaken for the instance (design 0011 D8):
// on darwin a kqueue EVFILT_PROC event with NOTE_EXIT, and on Windows a
// process handle opened with SYNCHRONIZE that is not yet signaled. A
// process that has already exited, or a PID that names none, gives an
// error.
func WatchProcess(pid int) (ProcessWatch, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("watch process: invalid pid %d", pid)
	}
	return watchProcess(pid)
}

// errExited is the error of WatchProcess on Windows for a process that has
// exited but whose object another handle still keeps.
var errExited = errors.New("the process has exited")

// The WaitForSingleObject values of the Windows watch, as literals (design
// 0011 D2); TestWindowsLiterals checks them on Windows.
const (
	waitObject0 = 0x0        // WAIT_OBJECT_0: the process has exited
	waitTimeout = 0x102      // WAIT_TIMEOUT
	waitFailed  = 0xFFFFFFFF // WAIT_FAILED
	infinite    = 0xFFFFFFFF // INFINITE
)

// handleWatch is the Windows watch: a process handle with SYNCHRONIZE
// access, which becomes signaled when the process exits. The handle keeps
// the process object, and so its PID, from being reused while the watch
// is open. The calls are injected, so that tests run its decisions on any
// host.
type handleWatch struct {
	h uintptr
	// wait is WaitForSingleObject: it returns the wait result, or an error
	// with WAIT_FAILED.
	wait func(h uintptr, ms uint32) (uint32, error)
	// close is CloseHandle.
	close  func(h uintptr) error
	exited bool
	closed bool
}

// openHandleWatch turns the handle that OpenProcess returned for pid into
// a watch. Windows keeps the object of an exited process, and with it the
// PID, while any handle to it is open anywhere, so OpenProcess also opens
// a process that has exited (OI-0006 AY-R1). A wait of 0 ms tells the two
// apart: a signaled handle gives an error, as darwin's ESRCH does. The
// handle is closed unless the watch takes it.
func openHandleWatch(pid int, h uintptr, wait func(h uintptr, ms uint32) (uint32, error), close func(h uintptr) error) (*handleWatch, error) {
	ev, err := wait(h, 0)
	switch {
	case err != nil:
		err = fmt.Errorf("watch process %d: %w", pid, os.NewSyscallError("WaitForSingleObject", err))
	case ev == waitTimeout:
		return &handleWatch{h: h, wait: wait, close: close}, nil
	case ev == waitObject0:
		err = fmt.Errorf("watch process %d: %w", pid, errExited)
	default:
		err = fmt.Errorf("watch process %d: unexpected wait result %#x", pid, ev)
	}
	close(h)
	return nil, err
}

func (w *handleWatch) Wait(timeout time.Duration) error {
	if w.exited {
		return nil
	}
	if w.closed {
		return errors.New("wait for the process: watch closed")
	}
	ev, err := w.wait(w.h, waitMillis(timeout))
	switch {
	case err != nil:
		return fmt.Errorf("wait for the process: %w", err)
	case ev == waitObject0:
		w.exited = true
		return nil
	case ev == waitTimeout:
		return ErrStillRunning
	}
	return fmt.Errorf("wait for the process: unexpected wait result %#x", ev)
}

func (w *handleWatch) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.close(w.h)
}

// waitMillis converts a timeout to WaitForSingleObject's milliseconds: it
// rounds up, so that a wait never ends before the timeout, gives 0 for a
// timeout that has passed, and stays below INFINITE, so that a long timeout
// still ends.
func waitMillis(d time.Duration) uint32 {
	if d <= 0 {
		return 0
	}
	ms := d / time.Millisecond
	if d%time.Millisecond != 0 {
		ms++
	}
	if ms >= infinite {
		return infinite - 1
	}
	return uint32(ms)
}
