package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felenko/uitest/internal/core/crawl"
	"github.com/felenko/uitest/internal/core/event"
	"github.com/felenko/uitest/internal/core/uihooks"
)

// cmdCrawl attaches to a running, already-logged-in app over its UiHooks
// pipe and discovers a tree of screens: the current one, plus everything
// reachable by auto-switching TabControls and taking one bounded, denylist-
// gated click past every other clickable control (see internal/core/crawl).
// It does not launch the app or drive a login screen — that's the operator's
// job before running this.
func cmdCrawl(args []string) int {
	fs := newFlagSet("crawl")
	pipeName := fs.String("pipe", "", "UiHooks pipe name (required) — matches UIHOOKS_PIPE_NAME on the running app")
	out := fs.String("out", "", "output dir (default ./test-results/<timestamp>)")
	maxDepth := fs.Int("max-depth", 3, "max navigation hops from the start screen")
	maxScreens := fs.Int("max-screens", 200, "max screens to discover before stopping")
	denylist := fs.String("denylist", "", "comma-separated extra denylist keywords (merged with the built-in list)")
	timeout := fs.Duration("timeout", 30*time.Second, "how long to wait for the pipe to become available")
	logLevel := fs.String("log-level", "info", "log level")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *pipeName == "" {
		fmt.Fprintln(os.Stderr, "error: crawl requires -pipe <name>")
		return 2
	}

	outDir := *out
	if outDir == "" {
		outDir = filepath.Join("test-results", time.Now().Format("20060102-150405"))
	}

	bus := event.New()
	bus.Subscribe(newConsole(*logLevel).handle)

	fmt.Printf("Connecting to pipe %q (timeout %s)...\n", *pipeName, *timeout)
	client, err := uihooks.Connect(*pipeName, *timeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	defer client.Close()

	var lastSave time.Time
	const saveInterval = 3 * time.Second

	opts := crawl.Options{
		PipeName:   *pipeName,
		MaxDepth:   *maxDepth,
		MaxScreens: *maxScreens,
		Denylist:   splitCSV(*denylist),
		OnProgress: func(partial *crawl.Result) {
			// Crash-safe: if the app under test (or the crawl itself) dies
			// mid-run, whatever was discovered up to the last save survives —
			// same output path throughout, since crawl.Save names the file
			// from partial.StartedAt, which never changes across calls.
			if time.Since(lastSave) < saveInterval {
				return
			}
			if _, err := crawl.Save(partial, outDir); err == nil {
				lastSave = time.Now()
			}
		},
	}

	result, err := crawl.New(client, opts, bus).Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	path, err := crawl.Save(result, outDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error writing crawl result: %v\n", err)
		return 2
	}

	fmt.Printf("\nDiscovered %d screen(s).\n", result.ScreenCount)
	if result.HitScreenCap {
		fmt.Printf("Stopped because -max-screens (%d) was reached — there may be more to find. Raise it and rerun if this looks short.\n", *maxScreens)
	}
	if len(result.Skipped) > 0 {
		fmt.Printf("%d candidate(s) found but not explored (denylisted, or the app rejected the action) — see \"skipped\" in the result file:\n", len(result.Skipped))
		for i, s := range result.Skipped {
			if i >= 10 {
				fmt.Printf("  ... and %d more\n", len(result.Skipped)-10)
				break
			}
			fmt.Printf("  · [%s] %s — %s\n", s.Kind, s.ID, s.Reason)
		}
	}
	fmt.Printf("Result: %s\n", path)
	return 0
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
