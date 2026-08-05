//go:build !windows

package runner

import "os/exec"

// hideWindow is a no-op off Windows (console windows are a Windows concept;
// this exists only so the module still builds on other platforms).
func hideWindow(cmd *exec.Cmd) {}
