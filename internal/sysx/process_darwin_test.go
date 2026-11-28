package sysx

import (
	"errors"
	"os/exec"
	"testing"
	"time"
)

// TestWatchProcessDarwin checks the kqueue watch of design 0011 D8 on a
// child process: it is still running within a short timeout, the exit
// ends the wait without waiting for the timeout and before the parent
// reaps the child, later waits report the exit, and a PID whose process
// has exited and been reaped cannot be watched.
func TestWatchProcessDarwin(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	w, err := WatchProcess(pid)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal(err)
	}
	defer w.Close()
	start := time.Now()
	if err := w.Wait(50 * time.Millisecond); !errors.Is(err, ErrStillRunning) {
		t.Errorf("running process: %v", err)
	}
	if el := time.Since(start); el < 50*time.Millisecond {
		t.Errorf("waited %v, less than the timeout", el)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if err := w.Wait(10 * time.Second); err != nil {
		t.Errorf("exit: %v", err)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("exit seen after %v", el)
	}
	cmd.Wait()
	if err := w.Wait(time.Second); err != nil {
		t.Errorf("after the exit: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if w2, err := WatchProcess(pid); err == nil {
		w2.Close()
		t.Errorf("watched the reaped pid %d", pid)
	}
}
