package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// stopCause is what started the shutdown (design 0006 D6, 0011 D8).
type stopCause int

const (
	// causeTerminate is SIGTERM: launchd's stop on darwin, and on Windows
	// closing the console window, after which Windows ends the process
	// within 5 s.
	causeTerminate stopCause = iota
	// causeInterrupt is SIGINT: Ctrl+C, and on Windows also Ctrl+Break.
	causeInterrupt
	// causeStopRequest is POST /v1/stop, which cuttle stop sends.
	causeStopRequest
)

// signalCause maps a stopping signal to its cause; serve stops only on
// SIGTERM and SIGINT.
func signalCause(sig os.Signal) stopCause {
	if sig == syscall.SIGINT {
		return causeInterrupt
	}
	return causeTerminate
}

// budget bounds the steps of a shutdown (design 0006 D6): the wait for
// in-flight plain-HTTP exchanges, the wait for request handlers after every
// connection is closed, and the statistics flush.
type budget struct {
	exchanges, handlers, stats time.Duration
}

// The drain budgets of design 0011 D8. The full one takes at most 7 s and
// leaves 1 s of P5's 8 s; the console-close one takes 4 s and leaves 1 s
// before Windows ends the process at 5 s.
var (
	fullBudget         = budget{exchanges: 5 * time.Second, handlers: time.Second, stats: time.Second}
	consoleCloseBudget = budget{exchanges: 2500 * time.Millisecond, handlers: 500 * time.Millisecond, stats: time.Second}
)

// drainBudget selects the budget for cause on goos (design 0011 D8):
// SIGTERM on Windows, which closing the console window sends, gets the
// console-close budget; every other cause, any stop request included, gets
// the full budget.
func drainBudget(goos string, cause stopCause) budget {
	if goos == sysx.Windows.GOOS && cause == causeTerminate {
		return consoleCloseBudget
	}
	return fullBudget
}

// stopTimeout is how long cuttle stop waits for the instance to exit by
// default, the formula's stop_timeout (design 0011 D8).
const stopTimeout = 15 * time.Second

// watchProcess opens the watch on the instance; tests replace it.
var watchProcess = sysx.WatchProcess

// cmdStop asks the running instance to stop and waits for its exit
// (design 0011 D8). It checks the socket directory before it dials, reads
// the instance's PID from its status, and opens a watch on that process
// before it sends the stop request, so that a process that later reuses
// the PID is never taken for the instance. The answer must name the
// watched PID. --timeout bounds the whole command.
func cmdStop(args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("stop", stderr)
	timeout := fl.Duration("timeout", stopTimeout, "how long to wait for the service to exit, `DURATION`")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		return exitUsage
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "cuttle: --timeout must be positive")
		return exitUsage
	}
	p, err := controlPaths(lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	deadline := time.Now().Add(*timeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	c := control.NewClient(p.Control.Path)
	st, err := c.Status(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	w, err := watchProcess(st.PID)
	if err != nil {
		fmt.Fprintf(stderr, "cuttle: cannot watch the running service (pid %d): %v\n", st.PID, err)
		return exitFailure
	}
	defer w.Close()
	pid, err := c.Stop(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	if pid != st.PID {
		fmt.Fprintf(stderr, "cuttle: the stop request at %s reached pid %d, not the watched pid %d; not waiting\n",
			p.Control.Path, pid, st.PID)
		return exitFailure
	}
	if err := w.Wait(time.Until(deadline)); err != nil {
		if errors.Is(err, sysx.ErrStillRunning) {
			fmt.Fprintf(stderr, "cuttle: the service (pid %d) is still running after %s\n", pid, *timeout)
		} else {
			fmt.Fprintf(stderr, "cuttle: waiting for the service (pid %d): %v\n", pid, err)
		}
		return exitFailure
	}
	fmt.Fprintf(stdout, "stopped (pid %d)\n", pid)
	return exitOK
}
