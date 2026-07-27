// Package browser provides a CDP-backed web automation driver.
// The runner acquires one browser instance per session and routes web commands to it.
package browser

import "context"

// Selector identifies a DOM element by CSS selector or XPath expression.
type Selector struct {
	CSS   string // CSS query selector
	XPath string // XPath expression (used when CSS is empty)
}

// String returns the effective selector string for logging.
func (s Selector) String() string {
	if s.CSS != "" {
		return s.CSS
	}
	return s.XPath
}

// IsZero reports whether no selector was provided.
func (s Selector) IsZero() bool { return s.CSS == "" && s.XPath == "" }

// Config controls how the browser is launched.
type Config struct {
	Type       string // "chrome" | "edge" (default: chrome)
	Headless   bool   // true = no visible window; false = headed (default for UI testing)
	Executable string // optional explicit path to the browser binary
}

// Driver is the web automation interface used by the runner.
// All methods receive a caller context for timeout/cancellation propagation.
type Driver interface {
	// Navigation
	Navigate(ctx context.Context, url string) error
	CurrentURL(ctx context.Context) (string, error)
	PageReady(ctx context.Context) (bool, error)

	// DOM queries — cheap, deterministic, no AI cost.
	Exists(ctx context.Context, sel Selector) (bool, error)
	Text(ctx context.Context, sel Selector) (string, error)
	Value(ctx context.Context, sel Selector) (string, error)
	Attribute(ctx context.Context, sel Selector, attr string) (string, error)

	// DOM actions
	Click(ctx context.Context, sel Selector) error
	Fill(ctx context.Context, sel Selector, text string) error

	// Escape hatch
	Eval(ctx context.Context, script string) (string, error)

	// Lifecycle
	Close()
}
