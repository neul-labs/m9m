//go:build !windows

package migration

import "os/exec"

func hideAgentWindow(*exec.Cmd) {}
