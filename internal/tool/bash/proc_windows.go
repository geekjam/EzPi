//go:build windows

package bash

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// detachedProcess is DETACHED_PROCESS, which is not exported by every Go
// version's syscall package.
const detachedProcess = 0x00000008

// sysProcAttr creates a new process group so taskkill /T can kill the tree.
func sysProcAttr(detached bool) *syscall.SysProcAttr {
	flags := uint32(syscall.CREATE_NEW_PROCESS_GROUP)
	if detached {
		flags |= detachedProcess
	}
	return &syscall.SysProcAttr{CreationFlags: flags}
}

// killProcessTree kills the process tree with taskkill, falling back to
// killing the direct process when taskkill is unavailable.
func killProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run(); err == nil {
		return nil
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Kill()
}
