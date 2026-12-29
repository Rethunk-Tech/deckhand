//go:build !windows

package install

import (
	"os/exec"
	"syscall"
)

// ownSession takes the installer off any terminal and makes a cancel kill everything it started.
func ownSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
