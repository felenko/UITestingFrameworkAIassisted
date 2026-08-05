//go:build windows

package ai

import (
	"os/exec"
	"syscall"
)

// hideWindow suppresses the console window Windows would otherwise pop up
// for the AI provider subprocess (claude/codex/cursor are Node/CLI tools
// with no console of their own to inherit from the windowless GUI). Left
// visible, that window can steal focus from — or sit on top of — the app
// under test mid-run.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
