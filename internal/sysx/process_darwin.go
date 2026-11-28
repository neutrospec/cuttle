package sysx

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
)

// kqueueWatch is the darwin watch: a kqueue with an EVFILT_PROC event for
// NOTE_EXIT, which the kernel ties to the process itself rather than to its
// PID, so that a later process with the same PID never fires it.
type kqueueWatch struct {
	mu     sync.Mutex
	kq     int
	exited bool
	closed bool
}

func watchProcess(pid int) (ProcessWatch, error) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, os.NewSyscallError("kqueue", err)
	}
	syscall.CloseOnExec(kq)
	ev := syscall.Kevent_t{
		Ident:  uint64(pid),
		Filter: syscall.EVFILT_PROC,
		Flags:  syscall.EV_ADD | syscall.EV_ONESHOT,
		Fflags: syscall.NOTE_EXIT,
	}
	// With no event slots, kevent registers the change and returns at once;
	// a PID without a running process fails with ESRCH.
	if _, err := syscall.Kevent(kq, []syscall.Kevent_t{ev}, nil, nil); err != nil {
		syscall.Close(kq)
		return nil, fmt.Errorf("watch process %d: %w", pid, os.NewSyscallError("kevent", err))
	}
	return &kqueueWatch{kq: kq}, nil
}

func (w *kqueueWatch) Wait(timeout time.Duration) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.exited {
		return nil
	}
	if w.closed {
		return errors.New("wait for the process: watch closed")
	}
	deadline := time.Now().Add(timeout)
	events := make([]syscall.Kevent_t, 1)
	for {
		left := max(time.Until(deadline), 0)
		ts := syscall.NsecToTimespec(left.Nanoseconds())
		n, err := syscall.Kevent(w.kq, nil, events, &ts)
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case err != nil:
			return fmt.Errorf("wait for the process: %w", os.NewSyscallError("kevent", err))
		case n > 0 && events[0].Flags&syscall.EV_ERROR != 0:
			return fmt.Errorf("wait for the process: %w", os.NewSyscallError("kevent", syscall.Errno(events[0].Data)))
		case n > 0 && events[0].Fflags&syscall.NOTE_EXIT != 0:
			w.exited = true
			return nil
		}
		if left == 0 {
			return ErrStillRunning
		}
	}
}

func (w *kqueueWatch) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	return syscall.Close(w.kq)
}
