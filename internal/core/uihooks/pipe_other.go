//go:build !windows

package uihooks

import (
	"fmt"
	"io"
	"runtime"
	"time"
)

// dialPipe is unsupported outside Windows — UiHooks only ever runs inside a
// Windows WPF/WinForms host, so this exists purely so the module still
// builds (e.g. for `go vet`) on other platforms.
func dialPipe(pipeName string, timeout time.Duration) (io.ReadWriteCloser, error) {
	return nil, fmt.Errorf("uihooks: named pipes are not supported on %q (Windows only)", runtime.GOOS)
}
