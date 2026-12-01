package sysx

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeHandle is an injected WaitForSingleObject and CloseHandle.
type fakeHandle struct {
	results []uint32
	errs    []error
	waits   []uint32
	closes  int
}

func (f *fakeHandle) wait(h uintptr, ms uint32) (uint32, error) {
	if h != 42 {
		return waitFailed, errors.New("wrong handle")
	}
	f.waits = append(f.waits, ms)
	r, err := f.results[0], f.errs[0]
	f.results, f.errs = f.results[1:], f.errs[1:]
	return r, err
}

func (f *fakeHandle) close(h uintptr) error {
	if h != 42 {
		return errors.New("wrong handle")
	}
	f.closes++
	return nil
}

func (f *fakeHandle) watch() *handleWatch {
	return &handleWatch{h: 42, wait: f.wait, close: f.close}
}

// TestOpenHandleWatch checks the open decision of the Windows process
// watch (design 0011 D8, OI-0006 AY-R1) with an injected wait. OpenProcess
// also opens a process that has exited while another handle keeps its
// object, so the open checks with a wait of 0 ms: an unsignaled handle
// becomes the watch and stays open, while a signaled handle gives an error
// that says the process has exited, and a failed or unknown check gives
// another error; each error closes the handle once.
func TestOpenHandleWatch(t *testing.T) {
	f := &fakeHandle{results: []uint32{waitTimeout, waitObject0}, errs: []error{nil, nil}}
	w, err := openHandleWatch(7, 42, f.wait, f.close)
	if err != nil || w == nil {
		t.Fatalf("running process: %v, %v", w, err)
	}
	if f.closes != 0 || len(f.waits) != 1 || f.waits[0] != 0 {
		t.Errorf("running process: closes %d, waits %v", f.closes, f.waits)
	}
	if err := w.Wait(time.Second); err != nil {
		t.Errorf("exit: %v", err)
	}
	if w.Close() != nil || f.closes != 1 {
		t.Errorf("closes %d", f.closes)
	}

	for _, c := range []struct {
		name   string
		result uint32
		err    error
		exited bool
	}{
		{"exited", waitObject0, nil, true},
		{"WAIT_FAILED", waitFailed, errors.New("access denied"), false},
		{"WAIT_ABANDONED", 0x80, nil, false},
	} {
		f := &fakeHandle{results: []uint32{c.result}, errs: []error{c.err}}
		w, err := openHandleWatch(7, 42, f.wait, f.close)
		if w != nil || err == nil {
			t.Errorf("%s: watch %v, error %v", c.name, w, err)
			continue
		}
		if errors.Is(err, errExited) != c.exited || !strings.HasPrefix(err.Error(), "watch process 7: ") {
			t.Errorf("%s: error %q", c.name, err)
		}
		if f.closes != 1 || len(f.waits) != 1 || f.waits[0] != 0 {
			t.Errorf("%s: closes %d, waits %v", c.name, f.closes, f.waits)
		}
	}
}

// TestHandleWatch checks the decisions of the Windows process watch
// (design 0011 D8) with an injected wait: a signaled handle is an exit,
// which later calls report without waiting again; WAIT_TIMEOUT is
// ErrStillRunning; WAIT_FAILED and unknown results are errors; and Close
// closes the handle once.
func TestHandleWatch(t *testing.T) {
	f := &fakeHandle{results: []uint32{waitTimeout, waitObject0}, errs: []error{nil, nil}}
	w := f.watch()
	if err := w.Wait(1500 * time.Millisecond); !errors.Is(err, ErrStillRunning) {
		t.Errorf("timeout: %v", err)
	}
	if err := w.Wait(time.Second); err != nil {
		t.Errorf("exit: %v", err)
	}
	if err := w.Wait(time.Second); err != nil {
		t.Errorf("after the exit: %v", err)
	}
	if len(f.waits) != 2 || f.waits[0] != 1500 || f.waits[1] != 1000 {
		t.Errorf("waits %v", f.waits)
	}
	if w.Close() != nil || w.Close() != nil || f.closes != 1 {
		t.Errorf("closes %d", f.closes)
	}

	f = &fakeHandle{results: []uint32{waitFailed, 0x80}, errs: []error{errors.New("invalid handle"), nil}}
	w = f.watch()
	if err := w.Wait(time.Second); err == nil || errors.Is(err, ErrStillRunning) {
		t.Errorf("WAIT_FAILED: %v", err)
	}
	if err := w.Wait(time.Second); err == nil || errors.Is(err, ErrStillRunning) {
		t.Errorf("WAIT_ABANDONED: %v", err)
	}
	w.Close()
	if err := w.Wait(time.Second); err == nil || len(f.waits) != 2 {
		t.Errorf("after Close: %v, waits %v", err, f.waits)
	}
}

// TestWaitMillis checks the timeout conversion of the Windows watch: it
// rounds up, a passed timeout waits 0 ms, and no timeout reaches INFINITE.
func TestWaitMillis(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want uint32
	}{
		{-time.Second, 0},
		{0, 0},
		{time.Nanosecond, 1},
		{time.Millisecond, 1},
		{time.Millisecond + 1, 2},
		{15 * time.Second, 15000},
		{time.Duration(infinite) * time.Millisecond, infinite - 1},
		{1<<63 - 1, infinite - 1},
	} {
		if got := waitMillis(c.d); got != c.want {
			t.Errorf("waitMillis(%v) = %d, want %d", c.d, got, c.want)
		}
	}
}

// TestWatchProcessInvalidPID checks that no watch opens for a PID that
// names no process on any platform.
func TestWatchProcessInvalidPID(t *testing.T) {
	for _, pid := range []int{0, -1} {
		if w, err := WatchProcess(pid); err == nil {
			w.Close()
			t.Errorf("WatchProcess(%d) succeeded", pid)
		}
	}
}
