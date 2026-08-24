package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/felenko/uitest/internal/core/coverage"
	"github.com/felenko/uitest/internal/core/crawl"
	"github.com/felenko/uitest/internal/core/locator"
	"github.com/felenko/uitest/internal/core/session"
)

// cmdCoverage answers, statically, which of a saved crawl tree's interactive
// controls a YAML session's steps/asserts actually reference — no live app
// needed. Meant as the gap-finder for adding new test coverage: run it
// against the current suite and a fresh `uitest crawl`, and every screen it
// prints still has controls no step targets.
func cmdCoverage(args []string) int {
	fs := newFlagSet("coverage")
	sessionPath := fs.String("session", "", "session YAML file (required)")
	crawlPath := fs.String("crawl", "", "saved crawl JSON file, from `uitest crawl` (required)")
	out := fs.String("out", "", "also write the full report as JSON to this file")
	all := fs.Bool("all", false, "list every screen, including ones with no gaps (default: gaps only)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *sessionPath == "" || *crawlPath == "" {
		fmt.Fprintln(os.Stderr, "error: coverage requires -session <file.yaml> and -crawl <file.json>")
		return 2
	}

	sess, err := session.Load(*sessionPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: loading session: %v\n", err)
		return 2
	}
	// A session with no harvested locators yet is normal, not an error.
	store, _ := locator.Load(locator.PathFor(*sessionPath))
	targets := coverage.ExtractTargets(sess, store)

	result, err := crawl.Load(*crawlPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: loading crawl: %v\n", err)
		return 2
	}

	report := coverage.Match(targets, result)

	if *out != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: encoding report: %v\n", err)
			return 2
		}
		if err := os.WriteFile(*out, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "error: writing %s: %v\n", *out, err)
			return 2
		}
		fmt.Printf("report written to %s\n", *out)
	}

	pct := 0.0
	if report.TotalControls > 0 {
		pct = 100 * float64(report.CoveredControls) / float64(report.TotalControls)
	}
	fmt.Printf("%d / %d interactive control(s) covered (%.0f%%)\n", report.CoveredControls, report.TotalControls, pct)

	gapScreens := 0
	for _, sc := range report.Screens {
		hasGap := sc.Covered < sc.Total
		if !hasGap && !*all {
			continue
		}
		if hasGap {
			gapScreens++
		}
		fmt.Printf("\n%s — %d/%d covered\n", sc.Breadcrumb, sc.Covered, sc.Total)
		for _, c := range sc.Controls {
			if c.Covered && !*all {
				continue
			}
			mark := " "
			if c.Covered {
				mark = "x"
			}
			label := c.Label
			if label == "" {
				label = c.TypeName
			}
			fmt.Printf("  [%s] %s — %q (%s)\n", mark, c.ID, label, c.TypeName)
		}
	}
	if gapScreens == 0 {
		fmt.Println("\nno gaps — every interactive control the crawl found is referenced somewhere in the session")
	} else {
		fmt.Printf("\n%d screen(s) have at least one uncovered control\n", gapScreens)
	}
	return 0
}
