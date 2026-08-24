package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/felenko/uitest/internal/core/crawl"
	"github.com/felenko/uitest/internal/core/event"
	"github.com/felenko/uitest/internal/core/uihooks"
)

// --------------------------------------------------------------------------
// Crawl panel: attaches to a running, already-logged-in app over its UiHooks
// pipe (dotnet/UiHooks) and discovers a tree of screens (internal/core/crawl),
// independent of any loaded YAML session. State lives in the crawl* fields on
// app (bridge.go), following the same "independent of the active run"
// convention Review Results uses. Crawl results are saved under a fixed
// directory next to the running binary (crawlStoreDir), not the run's
// outDir, since a crawl isn't tied to any session.
// --------------------------------------------------------------------------

// crawlStoreDir is the base dir passed to crawl.Save/crawl.Load for
// GUI-initiated crawls, independent of any run's --out directory. crawl.Save
// itself appends a "crawls" subfolder (same convention the CLI uses under
// its --out dir), so this must NOT already end in "crawls" — it did once,
// producing a double-nested crawls/crawls/*.json on disk.
//
// Resolved relative to the running executable (not %APPDATA%) so crawl
// output stays inside the repo checkout next to the uitest binaries,
// portable across machines/checkouts instead of accumulating in a per-user
// profile folder.
func crawlStoreDir() string {
	dir := "."
	if exe, err := os.Executable(); err == nil {
		dir = filepath.Dir(exe)
	}
	return filepath.Join(dir, "crawl-store")
}

// crawlFilesGlob matches saved crawl JSON files under crawlStoreDir.
func crawlFilesGlob() string {
	return filepath.Join(crawlStoreDir(), "crawls", "*.json")
}

type crawlStartRequest struct {
	PipeName      string   `json:"pipeName"`
	MaxDepth      int      `json:"maxDepth,omitempty"`
	MaxScreens    int      `json:"maxScreens,omitempty"`
	Denylist      []string `json:"denylist,omitempty"`
	TimeoutSecond int      `json:"timeoutSeconds,omitempty"`
}

// handleCrawlStart connects to a UiHooks pipe and runs a crawl in the
// background; progress is polled via handleCrawlState.
func (a *app) handleCrawlStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req crawlStartRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PipeName == "" {
		jsonErr(w, "missing pipeName", http.StatusBadRequest)
		return
	}

	a.crawlMu.Lock()
	if a.crawlRunning {
		a.crawlMu.Unlock()
		jsonErr(w, "a crawl is already running", http.StatusBadRequest)
		return
	}
	a.crawlRunning = true
	a.crawlErr = ""
	a.crawlScreens = 0
	a.crawlResult = nil
	a.crawlResultPath = ""
	a.crawlHitCap = false
	if a.crawlClient != nil {
		_ = a.crawlClient.Close()
		a.crawlClient = nil
	}
	a.crawlMu.Unlock()

	timeout := time.Duration(req.TimeoutSecond) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	go a.runCrawl(req, timeout)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (a *app) runCrawl(req crawlStartRequest, timeout time.Duration) {
	defer func() {
		if rec := recover(); rec != nil {
			a.debugLog(fmt.Sprintf("crawl panic: %v", rec))
			a.crawlMu.Lock()
			a.crawlRunning = false
			a.crawlErr = fmt.Sprintf("internal error: %v", rec)
			a.crawlMu.Unlock()
		}
	}()

	client, err := uihooks.Connect(req.PipeName, timeout)
	if err != nil {
		a.crawlMu.Lock()
		a.crawlRunning = false
		a.crawlErr = err.Error()
		a.crawlMu.Unlock()
		return
	}

	bus := event.New()
	bus.Subscribe(a.handleCrawlEvent)

	var lastSave time.Time
	const saveInterval = 3 * time.Second

	opts := crawl.Options{
		PipeName:   req.PipeName,
		MaxDepth:   req.MaxDepth,
		MaxScreens: req.MaxScreens,
		Denylist:   req.Denylist,
		OnProgress: func(partial *crawl.Result) {
			// Crash-safe: if the app under test (or the crawl itself) dies
			// mid-run, whatever was discovered up to the last save survives —
			// same output path throughout, since crawl.Save names the file
			// from partial.StartedAt, which never changes across calls.
			if time.Since(lastSave) < saveInterval {
				return
			}
			if path, err := crawl.Save(partial, crawlStoreDir()); err == nil {
				lastSave = time.Now()
				a.crawlMu.Lock()
				a.crawlResultPath = path
				a.crawlMu.Unlock()
			}
		},
	}

	result, err := crawl.New(client, opts, bus).Run()
	if err != nil {
		_ = client.Close()
		a.crawlMu.Lock()
		a.crawlRunning = false
		a.crawlErr = err.Error()
		a.crawlMu.Unlock()
		return
	}

	path, saveErr := crawl.Save(result, crawlStoreDir())

	a.crawlMu.Lock()
	a.crawlRunning = false
	a.crawlResult = result
	a.crawlHitCap = result.HitScreenCap
	a.crawlClient = client // kept open for /crawl/rows lazy fetches
	if saveErr != nil {
		a.crawlErr = "crawl finished but saving failed: " + saveErr.Error()
	} else {
		a.crawlResultPath = path
	}
	a.crawlMu.Unlock()
}

// handleCrawlEvent updates crawl progress fields from the engine's event.Bus
// callbacks (event.CrawlScreenDiscovered / event.CrawlFinished).
func (a *app) handleCrawlEvent(e event.Event) {
	if e.Type != event.CrawlScreenDiscovered {
		return
	}
	a.crawlMu.Lock()
	a.crawlScreens = e.Total
	a.crawlMu.Unlock()
}

// handleCrawlState reports progress for polling.
func (a *app) handleCrawlState(w http.ResponseWriter, r *http.Request) {
	a.crawlMu.Lock()
	state := map[string]any{
		"running":      a.crawlRunning,
		"screens":      a.crawlScreens,
		"error":        a.crawlErr,
		"resultPath":   a.crawlResultPath,
		"hasResult":    a.crawlResult != nil,
		"canFetchRow":  a.crawlClient != nil,
		"hitScreenCap": a.crawlHitCap,
	}
	a.crawlMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(state)
}

// handleCrawlResult returns a finished crawl: the in-memory one just run, or
// (with ?path=) a previously saved one loaded from disk.
func (a *app) handleCrawlResult(w http.ResponseWriter, r *http.Request) {
	if path := r.URL.Query().Get("path"); path != "" {
		res, err := crawl.Load(path)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
		return
	}

	a.crawlMu.Lock()
	res := a.crawlResult
	a.crawlMu.Unlock()
	if res == nil {
		jsonErr(w, "no crawl result available", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// handleCrawlList lists previously saved crawl result files, newest first.
func (a *app) handleCrawlList(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Path    string    `json:"path"`
		ModTime time.Time `json:"modTime"`
	}

	var entries []entry
	matches, _ := filepath.Glob(crawlFilesGlob())
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil {
			entries = append(entries, entry{Path: m, ModTime: info.ModTime()})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ModTime.After(entries[j].ModTime) })

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"crawls": entries})
}

// handleCrawlRows lazily fetches full row/column data for a list control
// found during the crawl, via the pipe connection kept open after Run() —
// full row data deliberately isn't embedded in every snapshot (see
// dotnet/UiHooks README's rows op), so the panel fetches it on expand.
func (a *app) handleCrawlRows(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		jsonErr(w, "missing id", http.StatusBadRequest)
		return
	}

	a.crawlMu.Lock()
	client := a.crawlClient
	a.crawlMu.Unlock()
	if client == nil {
		jsonErr(w, "no live pipe connection for this crawl (reopened from disk, or the app was closed)", http.StatusBadRequest)
		return
	}

	data, supported, err := client.Rows(id)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"supported":       supported,
		"columns":         data.Columns,
		"rows":            data.Rows,
		"selectedIndices": data.SelectedIndices,
	})
}
