package testenv

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts cmd in a process group of its own, so that
// killProcessGroup also ends the helpers it starts.
func setProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// killProcessGroup kills the process group that pid leads.
func killProcessGroup(pid int) { syscall.Kill(-pid, syscall.SIGKILL) }
