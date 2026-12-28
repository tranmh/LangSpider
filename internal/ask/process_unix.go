//go:build unix

package ask

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup makes the end of the context kill a command with all the
// processes that it has started.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
