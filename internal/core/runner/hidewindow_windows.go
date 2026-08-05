//go:build windows

package runner

import (
	"os/exec"
	"syscall"
)

// hideWindow suppresses the console window Windows would otherwise pop up
// for a subprocess. Used by execute_script when the step opts in via
// hideWindow: true — left visible by default, since scripts often expect to
// be watched or interacted with.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
