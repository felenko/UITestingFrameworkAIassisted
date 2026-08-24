package main

import (
	"encoding/json"
	"net/http"
	"sort"

	"github.com/felenko/uitest/internal/core/coverage"
	"github.com/felenko/uitest/internal/core/locator"
	"github.com/felenko/uitest/internal/core/session"
)

// --------------------------------------------------------------------------
// Coverage: which crawl-tree controls a loaded YAML session actually touches
// (internal/core/coverage — shared with `uitest coverage`, so the GUI and
// the CLI never disagree about what counts as a match). Matching against the
// currently-loaded crawl tree happens client-side in ui.html, walking the
// tree it already rendered; this handler only extracts the session's own
// target identifiers.
// --------------------------------------------------------------------------

type coverageResult struct {
	Exact  []string `json:"exact"`
	ByName []string `json:"byName"`
}

func (a *app) handleSessionCoverage(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		a.mu.Lock()
		path = a.sessionPath
		a.mu.Unlock()
	}
	if path == "" {
		jsonErr(w, "no session loaded and no path given", http.StatusBadRequest)
		return
	}
	sess, err := session.Load(path)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	// A session with no harvested locators yet is normal, not an error —
	// locator.Load already returns an empty store for a missing file.
	store, _ := locator.Load(locator.PathFor(path))

	targets := coverage.ExtractTargets(sess, store)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(coverageResult{
		Exact:  sortedSetKeys(targets.Exact),
		ByName: sortedSetKeys(targets.ByName),
	})
}

func sortedSetKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
