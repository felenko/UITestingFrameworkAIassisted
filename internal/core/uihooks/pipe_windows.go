//go:build windows

package uihooks

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// dialPipe opens \\.\pipe\<pipeName>, retrying while the pipe doesn't exist
// yet (host app hasn't started/reached StartIfEnabled) or is busy (another
// client is attached — the protocol allows exactly one).
func dialPipe(pipeName string, timeout time.Duration) (io.ReadWriteCloser, error) {
	path := `\\.\pipe\` + pipeName
	namePtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("uihooks: invalid pipe name %q: %w", pipeName, err)
	}

	deadline := time.Now().Add(timeout)
	for {
		handle, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			0,
			0,
		)
		if err == nil {
			return os.NewFile(uintptr(handle), path), nil
		}

		retryable := errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PIPE_BUSY)
		if !retryable {
			return nil, fmt.Errorf("uihooks: connect to pipe %q: %w", pipeName, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("uihooks: pipe %q not available after %s: %w", pipeName, timeout, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
