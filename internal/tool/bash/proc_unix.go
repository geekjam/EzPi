//go:build !windows

package bash

import (
	"errors"
	"syscall"
)

// sysProcAttr puts the command in its own process group so the whole tree can
// be killed on timeout or cancellation. Detached commands use setsid.
func sysProcAttr(detached bool) *syscall.SysProcAttr {
	if detached {
		return &syscall.SysProcAttr{Setsid: true}
	}
	return &syscall.SysProcAttr{Setpgid: true}
}

// killProcessTree kills the process group started for pid.
func killProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
