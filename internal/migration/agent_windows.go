package migration

import (
	"os/exec"
	"syscall"
)

func hideAgentWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
