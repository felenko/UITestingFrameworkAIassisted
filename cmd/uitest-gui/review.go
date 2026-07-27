package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felenko/uitest/internal/core/platform"
	"github.com/felenko/uitest/internal/core/report"
	"github.com/felenko/uitest/internal/core/result"
)

// --------------------------------------------------------------------------
// Review Results: opening a results.json for review (the run that just
// finished, or any past report picked from disk), applying manual overrides,
// and attaching manually-captured evidence screenshots. State lives in
// a.reviewResults/a.reviewOutDir/a.reviewSourcePath (bridge.go's app struct),
// kept independent of the active run/session so reviewing a report can never
// be confused with (or clobbered by) an in-progress run.
// --------------------------------------------------------------------------

// handleReviewOpen loads an arbitrary results.json (or the results.json next
// to a picked report.html) from disk for review.
func (a *app) handleReviewOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		jsonErr(w, "missing path", http.StatusBadRequest)
		return
	}
	res, err := a.openExternalReview(req.Path)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// openExternalReview loads path (a results.json, or a report.html whose
// sibling results.json is used instead) independently of the active
// run/session, so a past report can always be opened standalone.
func (a *app) openExternalReview(path string) (*result.Results, error) {
	a.mu.Lock()
	running := a.running
	a.mu.Unlock()
	if running {
		return nil, fmt.Errorf("cannot open a report while a run is active")
	}

	if strings.EqualFold(filepath.Ext(path), ".html") {
		sibling := filepath.Join(filepath.Dir(path), "results.json")
		if _, serr := os.Stat(sibling); serr == nil {
			path = sibling
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var res result.Results
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	a.mu.Lock()
	a.reviewResults = &res
	a.reviewOutDir = filepath.Dir(path)
	a.reviewSourcePath = path
	a.reviewShotSeq = 0
	a.mu.Unlock()
	return &res, nil
}

// handleReviewCurrent returns whatever is currently loaded for review
// (nil if nothing has been opened yet), so the tab can (re)render without
// re-picking a file — e.g. right after a run finishes.
func (a *app) handleReviewCurrent(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	res := a.reviewResults
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"results": res})
}

// handleReviewPackage exports the currently reviewed report as a single
// self-contained HTML file (screenshots/CSS/JS inlined) at an
// arbitrary destination path — for sharing outside the run's output folder.
func (a *app) handleReviewPackage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		jsonErr(w, "missing path", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	res := a.reviewResults
	outDir := a.reviewOutDir
	a.mu.Unlock()
	if res == nil || outDir == "" {
		jsonErr(w, "no report open for review", http.StatusBadRequest)
		return
	}
	if _, err := report.WritePackaged(req.Path, outDir, res); err != nil {
		jsonErr(w, "package report: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"path": req.Path})
}

// overrideRequest is the body of POST /review/override.
type overrideRequest struct {
	CaseID   string  `json:"caseId"`
	AssertID string  `json:"assertId,omitempty"`
	Status   string  `json:"status,omitempty"`   // e.g. "passed"; empty leaves the verdict alone
	Clear    bool    `json:"clear,omitempty"`    // true removes any existing override entirely
	Retested *bool   `json:"retested,omitempty"` // set the "manually retested" flag explicitly
	Notes    *string `json:"notes,omitempty"`
	By       string  `json:"by,omitempty"`
}

func (a *app) handleReviewOverride(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req overrideRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.CaseID == "" {
		jsonErr(w, "missing caseId", http.StatusBadRequest)
		return
	}
	c, err := a.applyOverride(req)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c)
}

// applyOverride mutates the in-memory reviewResults (case-level, or
// assert-level when AssertID is set), persists results.json/report.html, and
// returns the updated case.
func (a *app) applyOverride(req overrideRequest) (*result.Case, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.reviewResults == nil || a.reviewOutDir == "" {
		return nil, fmt.Errorf("no report open for review")
	}
	c := findCase(a.reviewResults, req.CaseID)
	if c == nil {
		return nil, fmt.Errorf("case %q not found", req.CaseID)
	}
	if req.AssertID != "" {
		as := findAssert(c, req.AssertID)
		if as == nil {
			return nil, fmt.Errorf("assert %q not found in case %q", req.AssertID, req.CaseID)
		}
		applyOverrideFields(&as.ManualOverride, req)
	} else {
		applyOverrideFields(&c.ManualOverride, req)
	}
	result.RecomputeSummary(a.reviewResults)
	if err := ensureReviewDirs(a.reviewOutDir); err != nil {
		return nil, fmt.Errorf("save report: %w", err)
	}
	if _, err := report.WriteAll(a.reviewOutDir, a.reviewResults, false); err != nil {
		return nil, fmt.Errorf("save report: %w", err)
	}
	return c, nil
}

// ensureReviewDirs makes sure outDir/assets exists before a non-embedded
// report.WriteAll. Normally the runner's setupOutput creates this up front
// (internal/core/runner/runner.go), but a report opened from disk for review
// may have been generated with embed=true (no separate assets/ folder, e.g.
// a shared single-file report.html) or predate this directory convention.
func ensureReviewDirs(outDir string) error {
	return os.MkdirAll(filepath.Join(outDir, "assets"), 0o755)
}

// applyOverrideFields applies req onto *mo, creating it if needed (or
// clearing it entirely when req.Clear is set) — shared between case-level
// and assert-level overrides, which use the identical ManualOverride type.
func applyOverrideFields(mo **result.ManualOverride, req overrideRequest) {
	if req.Clear {
		*mo = nil
		return
	}
	if *mo == nil {
		*mo = &result.ManualOverride{By: os.Getenv("USERNAME")}
	}
	m := *mo
	if req.Status != "" {
		m.Status = result.Status(req.Status)
	}
	if req.Retested != nil {
		m.Retested = *req.Retested
	}
	if req.Notes != nil {
		m.Notes = *req.Notes
	}
	if req.By != "" {
		m.By = req.By
	}
	m.At = time.Now()
}

// evidenceRequest is the body of POST /review/screenshot.
type evidenceRequest struct {
	CaseID   string `json:"caseId"`
	AssertID string `json:"assertId,omitempty"`
	Source   string `json:"source"`         // "path" | "clipboard" | "capture"
	Data     string `json:"data,omitempty"` // source=path: a filesystem path; source=clipboard: base64 PNG
}

func (a *app) handleReviewScreenshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req evidenceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.CaseID == "" {
		jsonErr(w, "missing caseId", http.StatusBadRequest)
		return
	}
	c, err := a.attachEvidence(req)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c)
}

// attachEvidence saves a manually-supplied screenshot (browsed file,
// clipboard paste, or a fresh live capture) into reviewOutDir/screenshots,
// following the "<caseID>_<assertID>_manual-<n>.png" naming convention used
// alongside the automated "<caseID>_<assertID>_actual.png" evidence
// (internal/core/runner/validation.go), and appends it to the matching
// case/assert's ManualOverride.
func (a *app) attachEvidence(req evidenceRequest) (*result.Case, error) {
	a.mu.Lock()
	if a.reviewResults == nil || a.reviewOutDir == "" {
		a.mu.Unlock()
		return nil, fmt.Errorf("no report open for review")
	}
	outDir := a.reviewOutDir
	a.reviewShotSeq++
	seq := a.reviewShotSeq
	a.mu.Unlock() // release the lock for (potentially slow) file/capture I/O

	shotsDir := filepath.Join(outDir, "screenshots")
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create screenshots dir: %w", err)
	}
	label := req.AssertID
	if label == "" {
		label = "case"
	}
	name := fmt.Sprintf("%s_%s_manual-%d.png", req.CaseID, label, seq)
	dest := filepath.Join(shotsDir, name)

	switch req.Source {
	case "path":
		if req.Data == "" {
			return nil, fmt.Errorf("missing source path")
		}
		src, err := os.ReadFile(req.Data)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", req.Data, err)
		}
		if err := os.WriteFile(dest, src, 0o644); err != nil {
			return nil, fmt.Errorf("write evidence: %w", err)
		}
	case "clipboard":
		raw := req.Data
		if i := strings.Index(raw, ","); i >= 0 && strings.HasPrefix(raw, "data:") {
			raw = raw[i+1:] // strip a "data:image/png;base64," prefix if present
		}
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("decode clipboard image: %w", err)
		}
		if err := os.WriteFile(dest, decoded, 0o644); err != nil {
			return nil, fmt.Errorf("write evidence: %w", err)
		}
	case "capture":
		drv := platform.New()
		_ = drv.SetDPIAware()
		img, err := drv.CaptureScreen()
		if err != nil {
			return nil, fmt.Errorf("capture screen: %w", err)
		}
		f, err := os.Create(dest)
		if err != nil {
			return nil, fmt.Errorf("create evidence file: %w", err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			return nil, fmt.Errorf("encode evidence: %w", err)
		}
	default:
		return nil, fmt.Errorf("unknown source %q", req.Source)
	}

	rel, err := filepath.Rel(outDir, dest)
	if err != nil {
		rel = filepath.Join("screenshots", name)
	}
	rel = filepath.ToSlash(rel)

	a.mu.Lock()
	defer a.mu.Unlock()
	// reviewOutDir/reviewResults may have changed while the lock was released
	// for I/O above (e.g. the user opened a different report mid-capture).
	if a.reviewOutDir != outDir || a.reviewResults == nil {
		return nil, fmt.Errorf("review report changed during capture; try again")
	}
	c := findCase(a.reviewResults, req.CaseID)
	if c == nil {
		return nil, fmt.Errorf("case %q not found", req.CaseID)
	}
	var mo **result.ManualOverride
	if req.AssertID != "" {
		as := findAssert(c, req.AssertID)
		if as == nil {
			return nil, fmt.Errorf("assert %q not found in case %q", req.AssertID, req.CaseID)
		}
		mo = &as.ManualOverride
	} else {
		mo = &c.ManualOverride
	}
	if *mo == nil {
		*mo = &result.ManualOverride{By: os.Getenv("USERNAME")}
	}
	(*mo).Screenshots = append((*mo).Screenshots, rel)
	(*mo).At = time.Now()

	result.RecomputeSummary(a.reviewResults)
	if err := ensureReviewDirs(a.reviewOutDir); err != nil {
		return nil, fmt.Errorf("save report: %w", err)
	}
	if _, err := report.WriteAll(a.reviewOutDir, a.reviewResults, false); err != nil {
		return nil, fmt.Errorf("save report: %w", err)
	}
	return c, nil
}

func findCase(res *result.Results, caseID string) *result.Case {
	for i := range res.Cases {
		if res.Cases[i].ID == caseID {
			return &res.Cases[i]
		}
	}
	return nil
}

func findAssert(c *result.Case, assertID string) *result.Assert {
	for i := range c.Validation.Assert {
		if c.Validation.Assert[i].ID == assertID {
			return &c.Validation.Assert[i]
		}
	}
	return nil
}
