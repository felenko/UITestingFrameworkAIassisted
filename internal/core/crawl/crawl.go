// Package crawl discovers the shape of a running WPF/WinForms app over a
// UiHooks pipe connection: it snapshots the currently-visible control tree
// and, bounded by a heuristic + denylist (see Engine.explore), navigates
// through the app itself to discover more of it. The result is a tree of
// "screens" meant to define the scope of later regression comparison work —
// this package does not do any comparison itself.
package crawl

import (
	"fmt"
	"strings"
	"time"

	"github.com/felenko/uitest/internal/core/event"
	"github.com/felenko/uitest/internal/core/uihooks"
)

// PipeClient is the subset of *uihooks.Client the crawler needs. Defined here
// (rather than depending on the concrete type) so the engine can be tested
// against a fake without a live pipe.
type PipeClient interface {
	Snapshot(rootID string) (uihooks.Node, error)
	Click(id string) (supported bool, err error)
	Options(id string) (values []string, supported bool, err error)
	Set(id, value string) (supported bool, err error)
	Windows() ([]uihooks.WindowInfo, error)
	FocusWindow(id string) error
	CloseWindow(id string) (ok bool, err error)
}

// Screen is one recorded snapshot reached during a crawl.
type Screen struct {
	ReachedVia string       `json:"reachedVia"`       // "start", "<id>" (leaf click), or "<id>=<value>" (tab switch)
	Kind       string       `json:"kind,omitempty"`   // application | screen | state | tab | window
	Region     string       `json:"region,omitempty"` // semantic region represented by Snapshot
	Snapshot   uihooks.Node `json:"snapshot"`
	Children   []*Screen    `json:"children,omitempty"`
}

// Result is a full crawl run: a tree of screens plus run metadata.
type Result struct {
	PipeName    string    `json:"pipeName"`
	StartedAt   time.Time `json:"startedAt"`
	FinishedAt  time.Time `json:"finishedAt"`
	ScreenCount int       `json:"screenCount"`
	Denylist    []string  `json:"denylist"`
	Root        *Screen   `json:"root"`

	// HitScreenCap is true when MaxScreens was the reason exploration
	// stopped, rather than genuinely running out of candidates — a low cap
	// (or an unexpectedly wide/combinatorial part of the app) can silently
	// cut a crawl off partway through the nav panel with no other symptom,
	// so callers/UIs should surface this rather than let "N screens found"
	// read as "the whole app was covered".
	HitScreenCap bool `json:"hitScreenCap"`

	// Skipped records every candidate the crawler found but did not turn
	// into a screen, with why — denylisted, or the live pipe call
	// (options/set/click) came back unsupported/errored. Without this, a
	// missing screen and "the crawler chose not to try it" vs. "it tried and
	// the app rejected it" look identical from the saved tree alone.
	Skipped []SkipRecord `json:"skipped,omitempty"`
}

// SkipRecord explains why a discovered candidate control was not turned
// into a screen.
type SkipRecord struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // "tab" | "leaf"
	Reason string `json:"reason"`
}

// Options bounds a crawl. Zero values fall back to sensible defaults (see New).
type Options struct {
	PipeName   string   // informational only — the client is already connected
	MaxDepth   int      // default 3
	MaxScreens int      // default 200
	Denylist   []string // merged with defaultDenylist; case-insensitive substring match

	// OnProgress, if non-nil, is called synchronously every time a new
	// screen is added — same goroutine as Run, no concurrent access to the
	// tree, so a caller can safely serialize partial straight from the
	// callback. Meant for crash-safe incremental saving during a long crawl
	// (the app under test crashing mid-run is a real risk, not hypothetical);
	// callers typically throttle this themselves (e.g. save at most every
	// few seconds) rather than writing to disk on every single screen.
	OnProgress func(partial *Result)
}

// defaultDenylist gates leaf-click candidates (Button/MenuItem/Hyperlink-ish
// nodes that aren't structural tab navigation) — words that suggest a click
// would commit money, data, or a hardware side effect. Matched case-insensitive
// as a substring of the control's id or display text. "cancel"/"close" are
// deliberately not here: they're safe dismissal actions.
//
// "logoff"/"log off" ended a real crawl mid-run (confirmed: the pipe died —
// "uihooks: pipe closed by server" — right after clicking a MenuItem whose
// sibling was a File-menu Log Off/Exit pair) despite "logout"/"sign out"
// already being here: none of those three are substrings of one another,
// so a denylist has to spell out every real-world synonym an app actually
// uses, not just one. Matched with and without the space so it catches both
// an id-style "LogOff" and a label-style "Log Off".
//
// "restart"/"change password" are here for the same reason, from the same
// app's same File menu — "Change Password" opens a modal ShowDialog() the
// same way "Log Off"'s confirmation does (see looksLikeDialogOpener below
// for the broader, structural version of this problem: most of this app's
// "..."-suffixed menu items are almost certainly the same pattern, and no
// word list can enumerate all of them).
var defaultDenylist = []string{
	"delete", "remove", "drop", "purge",
	"save", "submit", "confirm", "approve", "post", "send",
	"pay", "charge", "refund", "issue", "void", "print",
	"export", "import",
	"logout", "log out", "logoff", "log off", "sign out", "sign off",
	"exit", "quit", "shutdown", "restart",
	"change password",
	"format", "reset", "clear all", "uninstall",
}

// Engine runs a single crawl against a connected PipeClient.
type Engine struct {
	client   PipeClient
	opts     Options
	bus      *event.Bus
	denylist []string

	started       time.Time
	root          *Screen
	screenCount   int
	visited       map[string]bool
	visitedWindow map[string]bool
	ownedWindow   map[string]bool
	skipped       []SkipRecord

	// Per-screen exploration metadata is intentionally kept out of the saved
	// JSON. A route is the minimal sequence needed to restore the live app to
	// the screen before trying its next sibling action.
	routes   map[*Screen][]routeStep
	contexts map[*Screen]string
}

// New builds an Engine. bus may be nil (progress events are then dropped).
func New(client PipeClient, opts Options, bus *event.Bus) *Engine {
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 3
	}
	if opts.MaxScreens <= 0 {
		opts.MaxScreens = 200
	}

	denylist := make([]string, 0, len(defaultDenylist)+len(opts.Denylist))
	denylist = append(denylist, defaultDenylist...)
	denylist = append(denylist, opts.Denylist...)

	return &Engine{
		client:        client,
		opts:          opts,
		bus:           bus,
		denylist:      denylist,
		visited:       make(map[string]bool),
		visitedWindow: make(map[string]bool),
		ownedWindow:   make(map[string]bool),
		routes:        make(map[*Screen][]routeStep),
		contexts:      make(map[*Screen]string),
	}
}

// Run crawls from the app's current state and returns the discovered tree.
// The app must already be running, logged in, and reachable over the pipe —
// Run does not launch anything or drive a login screen.
func (e *Engine) Run() (*Result, error) {
	e.started = time.Now()

	root, err := e.client.Snapshot("")
	if err != nil {
		return nil, fmt.Errorf("crawl: initial snapshot: %w", err)
	}
	preparedRoot := PrepareTree(root)
	_, rootLeaves := findCandidates(preparedRoot)
	if !hasCandidateRegion(rootLeaves, "Navigation") && e.restoreShellNavigation(preparedRoot) {
		// The app may already be left in a shell search mode from user activity
		// or a previous crawl. In VisualCasino that keeps the navigation-mode
		// TabControl visible but hides every Nav_* route button. Canonicalize to
		// Navigation before fixing the crawl's root/baseline, otherwise the
		// entire run mistakes the current content screen for a flat application.
		deadline := time.Now().Add(2 * time.Second)
		for {
			if canonical, snapshotErr := e.client.Snapshot(""); snapshotErr == nil {
				preparedRoot = PrepareTree(canonical)
				_, canonicalLeaves := findCandidates(preparedRoot)
				if hasCandidateRegion(canonicalLeaves, "Navigation") {
					break
				}
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	e.root = &Screen{ReachedVia: "start", Kind: "application", Region: "Application", Snapshot: preparedRoot}
	e.contexts[e.root] = "root"
	e.screenCount = 1
	e.publishScreen(e.root)
	e.reportProgress()
	e.explore(e.root, 0, "", nil)

	result := e.result()
	e.publishFinished(result)
	return result, nil
}

// result builds a Result snapshot from the engine's current state — used
// both for the final return value and, mid-run, for OnProgress.
func (e *Engine) result() *Result {
	return &Result{
		PipeName:     e.opts.PipeName,
		StartedAt:    e.started,
		FinishedAt:   time.Now(),
		ScreenCount:  e.screenCount,
		Denylist:     e.denylist,
		Root:         e.root,
		HitScreenCap: e.screenCount >= e.opts.MaxScreens,
		Skipped:      e.skipped,
	}
}

func (e *Engine) recordSkip(id, kind, reason string) {
	e.skipped = append(e.skipped, SkipRecord{ID: id, Kind: kind, Reason: reason})
}

// pruneAgainstStart drops any part of node that's structurally identical to
// the crawl's start screen (see PruneUnchangedFromRoot) — but only for
// windowScope == "" (a screen reached by ordinary navigation on the main
// shell itself, the same scope the start screen is in). Deliberately a
// no-op for anything inside an opened window: a real regression, caught by
// TestCrawl_DedupScopedPerWindowNotGlobal — a control inside a window can
// coincidentally share both id *and* content with something on the main
// shell (e.g. both happen to have a "Shared"/"Refresh" button), and dedup
// deliberately treats those as two independent candidates, one per window.
// Comparing across windows would silently drop the window's own copy from
// its findCandidates results, never clicking it at all — indistinguishable,
// from the crawler's perspective, from actual duplicate chrome. Comparing
// only within the same scope the baseline itself came from avoids that
// false positive; it just means this optimization doesn't (yet) also
// de-duplicate a window's own screens against each other.
func (e *Engine) pruneAgainstStart(node uihooks.Node, windowScope string) uihooks.Node {
	if e.root == nil || windowScope != "" {
		return node
	}
	return PruneUnchangedFromRoot(node, e.root.Snapshot)
}

func (e *Engine) reportProgress() {
	if e.opts.OnProgress != nil {
		e.opts.OnProgress(e.result())
	}
}

// candidate is a control the crawler found worth acting on.
type candidate struct {
	ID            string  // stable short id when unique, otherwise the structural Path
	Label         string  // display text used for denylist matching and ReachedVia labels
	Region        string  // Navigation, Content, Global, Status, or empty for older hooks
	SelectedValue *string // current value for a Tab; nil for ordinary candidates
}

type routeStep struct {
	kind  string // click | set
	id    string
	value string
}

type tabChild struct {
	screen *Screen
	id     string
	value  string
}

// explore recurses from screen, auto-switching every TabControl-like
// container it finds (reversible — switching away and back costs nothing)
// and, for everything else clickable that isn't denylisted, taking exactly
// one bounded hop on *this* screen (no further auto-recursion past a leaf
// click into the same window) — but see exploreNewWindows just below: a leaf
// click that opens a whole separate top-level window (a dialog or modeless
// form) is not the same case at all and *is* fully explored, recursively,
// via the pipe's windows/focus_window ops.
//
// A leaf click whose handler blocks the app's UI thread — WPF/WinForms modal
// ShowDialog(), MessageBox.Show(), or (found live in VisualCasino's "New
// Daily Log", which is neither of those) a hand-rolled Dispatcher.PushFrame()
// pump that only exits once a human closes the window — would otherwise hang
// that one pipe request forever, with no label-based heuristic able to catch
// it (nothing about "New Daily Log" looks dangerous from the outside). This
// package doesn't defend against that itself: UiHookServer does, with a
// per-request dispatcher timeout (dotnet/UiHooks/README.md) that returns a
// timeout error for the one hung request while leaving its underlying
// operation to leak harmlessly in the background — critically, *without*
// wedging the rest of the pipe connection, so a hung leaf click here just
// surfaces as Click returning an error, handled the same as any other failed
// click below (recorded as skipped, exploration continues normally).
//
// Dedup is global across the whole crawl (e.visited is keyed by action, not
// by which screen it was found on): a control that's part of the persistent
// shell — a status-bar/toolbar button, or a TabControl itself — shows up as
// a "candidate" again on every single screen explored underneath it, since
// nothing removes it from the tree. Scoping dedup per-screen-path instead of
// globally caused exactly the bug this comment now prevents: the same leaf
// button (e.g. a permanently-visible "Release Notes" action) got clicked
// once per discovered screen instead of once total, and a persistent
// TabControl caused combinatorial re-exploration of tab combinations already
// visited from a sibling screen.
//
// This screen's tab values are captured before ordinary leaves can open more
// windows and exhaust the screen budget. The originally selected values from
// screen.Snapshot are then restored before clicking leaves, because each pipe
// operation re-walks the *live* tree and a WPF TabControl only keeps its
// selected page's content live. Recursion into the captured tab children is
// deferred until every sibling value has been recorded: a persistent TabControl is
//
//	rediscovered on every screen underneath it (nothing removes it from
//	the tree). Recursing into a sibling immediately (depth-first) let
//	that nested screen's own tabs loop claim the *next* unvisited sibling
//	value for itself — before this loop got back around to it — chaining
//	every one of a single TabControl's own values N levels deep instead
//	of as N siblings at one level. On the same real app this consumed the
//	entire depth budget on one control's own tab list (11 search-criteria
//	tabs = 11 levels of depth) before anything past it got a turn either.
//
// windowScope namespaces the dedup keys below to whichever window this
// screen lives in ("" for the app's default root, else a WindowInfo.ID from
// exploreNewWindows) — without it, a control that happens to share an id
// with one in the main tree (very possible: both are frequently just
// positional, e.g. "Button[0]") would be wrongly treated as already-visited
// the first time it's seen in a newly opened window, or vice versa.
//
// windowTypeStack is the chain of WindowInfo.TypeName for every window
// currently being explored, outermost first — passed to exploreNewWindows so
// it can refuse to recurse into a newly opened window whose type is already
// its own ancestor (see exploreOneWindow's doc comment: a "New X" action
// available *inside* an X-editing window, e.g. VisualCasino's SIN Alert
// detail form's own toolbar reopening "New SIN Alert", chains unboundedly —
// each one is a genuinely distinct window instance, so nothing else here
// would ever dedup or denylist it away, and it will happily consume the
// entire depth budget re-opening the same screen instead of finding anything
// new. "" (the main root) is never on this stack; it can't recurse into
// itself the same way since it's a fixed, singular root, not something a
// click "opens".
func (e *Engine) explore(screen *Screen, depth int, windowScope string, windowTypeStack []string) {
	if depth >= e.opts.MaxDepth || e.screenCount >= e.opts.MaxScreens {
		return
	}

	// A shell that exposes a semantic Navigation region is an application
	// router, not a flat bag of buttons. Build one child screen per navigation
	// action and explore only that screen's Content region beneath it. This
	// keeps Back/Forward/global toolbar commands from mutating the shell before
	// primary routes get a chance, and mirrors the structure users actually see.
	if screen == e.root && windowScope == "" {
		_, leaves := findCandidates(screen.Snapshot)
		if hasCandidateRegion(leaves, "Navigation") {
			e.exploreNavigationShell(screen, depth, windowTypeStack, leaves)
			return
		}
	}

	// Capture tab pages before ordinary buttons. Editor windows frequently
	// contain buttons that open more editor windows; exploring those first can
	// consume the entire screen budget before this window's own tabs get a
	// turn. This happened live in VisualCasino: New SIN Alert, New Daily Log,
	// New Person, and New Incident Report all stopped at their General page.
	//
	// Only collection happens first. Recursion into the captured pages remains
	// deferred until after this screen's ordinary leaves, preserving sibling
	// tab structure and the one-hop leaf bound. Once collection is complete we
	// restore the selections recorded in the original snapshot so its default
	// page controls are still live when exploreLeaves verifies them.
	tabs, _ := e.candidatesFor(screen, screen.Snapshot)
	var tabChildren []tabChild
	current := screen.Snapshot
	leavesExplored := false
	if !allTabSelectionsKnown(tabs) {
		// Current hooks always expose a selected Tab value, but retain safe
		// behavior with an older server or a custom selector that does not. If
		// we cannot restore the original page, its controls must be clicked
		// before switching away or they may disappear from the live tree.
		current = e.exploreLeaves(screen, depth, windowScope, windowTypeStack)
		leavesExplored = true
		if windowScope != "" && !e.windowIsOpen(windowScope) {
			return
		}
		tabs, _ = e.candidatesFor(screen, current)
	}

	for _, t := range tabs {
		if e.screenCount >= e.opts.MaxScreens {
			break
		}

		// A control found here isn't necessarily specific to this screen —
		// found live: DispatchSearchForm (with its own tabControl2) is a
		// persistent widget on the main shell, present and rediscovered on
		// every single nav-tab screen (Navigation, SIN Search, DL Search,
		// ...), not something that opened just for this one. Its Options()
		// succeeded the *first* time it was found, but was attempted again
		// on every later screen that rediscovered it (Set() is deduped per
		// value, but Options() itself wasn't deduped per control at all) —
		// 12 more attempts, 12 more "No element with id" failures. Deduping
		// per control, plus the existence check below (for the case where a
		// control genuinely does go stale within a single screen's own tab
		// pass, the same way exploreLeaves' leaves can), means a persistent
		// control's Options() is attempted exactly once, ever.
		optionsDedupKey := e.visitScope(screen, windowScope) + "|tab-options:" + t.ID
		if e.visited[optionsDedupKey] {
			continue
		}

		if !existsInSnapshot(current, t.ID) {
			e.visited[optionsDedupKey] = true
			e.recordSkip(t.ID, "tab", "skipped: no longer present — an earlier action on this screen changed the live tree")
			continue
		}
		e.visited[optionsDedupKey] = true

		values, supported, err := e.client.Options(t.ID)
		if err != nil || !supported {
			e.recordSkip(t.ID, "tab", skipReason("options", err, supported))
			continue
		}

		for _, value := range values {
			if e.screenCount >= e.opts.MaxScreens {
				break
			}

			dedupKey := e.visitScope(screen, windowScope) + "|tab:" + t.ID + "=" + value
			if e.visited[dedupKey] {
				continue
			}
			e.visited[dedupKey] = true

			ok, err := e.client.Set(t.ID, value)
			if err != nil || !ok {
				e.recordSkip(t.ID+"="+value, "tab", skipReason("set", err, ok))
				continue
			}

			next, err := e.client.Snapshot("")
			if err != nil {
				e.recordSkip(t.ID+"="+value, "tab", "snapshot after set failed: "+err.Error())
				continue
			}
			current = next

			child := &Screen{ReachedVia: t.ID + "=" + value, Kind: "tab", Region: screen.Region, Snapshot: e.snapshotForRegion(next, windowScope, screen.Region)}
			screen.Children = append(screen.Children, child)
			e.routes[child] = appendRoute(e.routes[screen], routeStep{kind: "set", id: t.ID, value: value})
			e.contexts[child] = e.contextFor(screen) + "|tab:" + t.ID + "=" + value
			e.screenCount++
			e.publishScreen(child)
			e.reportProgress()
			tabChildren = append(tabChildren, tabChild{screen: child, id: t.ID, value: value})
		}
	}

	if !leavesExplored && len(tabChildren) > 0 {
		if err := e.restoreScreen(screen, windowScope); err != nil {
			e.recordSkip(screen.ReachedVia, "tab", "restore parent after tab discovery: "+err.Error())
		} else {
			e.restoreSelectedTabs(tabs)
		}
	}

	// Leaves remain bounded to candidates from this screen's historical
	// snapshot. The restoration above only returns the live window to the tab
	// pages represented by that snapshot after the collection pass.
	if !leavesExplored {
		e.exploreLeaves(screen, depth, windowScope, windowTypeStack)
		if windowScope != "" && !e.windowIsOpen(windowScope) {
			return
		}
	}

	for _, tab := range tabChildren {
		if e.screenCount >= e.opts.MaxScreens {
			return
		}
		// The collection pass leaves each TabControl on its last option. Restore
		// this sibling before exploring its historical snapshot, or every
		// candidate resolves against the last sibling's live control tree.
		if err := e.restoreScreen(tab.screen, windowScope); err != nil {
			e.recordSkip(tab.id+"="+tab.value, "tab", "restore before exploration: "+err.Error())
			continue
		}
		e.explore(tab.screen, depth+1, windowScope, windowTypeStack)
	}
}

func allTabSelectionsKnown(tabs []candidate) bool {
	for _, tab := range tabs {
		if tab.SelectedValue == nil {
			return false
		}
	}
	return true
}

// restoreSelectedTabs returns tab candidates to the values selected in the
// screen snapshot before discovery switched through their options. Candidates
// are in parent-before-child tree order, which is important for nested tabs:
// restoring an outer page first makes its inner TabControl live again for the
// following Set call. Selection-change handlers can still rebuild a control,
// so this is deliberately best-effort; the leaf pass revalidates existence.
func (e *Engine) restoreSelectedTabs(tabs []candidate) {
	for _, tab := range tabs {
		if tab.SelectedValue == nil {
			continue
		}
		_, _ = e.client.Set(tab.ID, *tab.SelectedValue)
	}
}

type navigationChild struct {
	screen *Screen
}

// exploreNavigationShell treats semantic navigation controls as routes into
// the replaceable Content region. Each route is restored before its content
// is explored, so sibling commands never inherit the previous route's state.
func (e *Engine) exploreNavigationShell(screen *Screen, depth int, windowTypeStack []string, leaves []candidate) {
	var children []navigationChild
	for _, nav := range leaves {
		if nav.Region != "Navigation" || e.screenCount >= e.opts.MaxScreens {
			continue
		}
		key := "root|navigate:" + nav.ID
		if e.visited[key] {
			continue
		}
		e.visited[key] = true
		if reason := denylistReason(e.denylist, nav.ID, nav.Label); reason != "" {
			e.recordSkip(nav.ID, "leaf", reason)
			continue
		}

		e.restoreShellNavigation(screen.Snapshot)
		fresh, err := e.client.Snapshot("")
		if err != nil {
			e.recordSkip(nav.ID, "leaf", "snapshot before navigation failed: "+err.Error())
			continue
		}
		if !existsInSnapshot(fresh, nav.ID) {
			e.recordSkip(nav.ID, "leaf", "navigation control is not present after restoring the shell")
			continue
		}

		beforeWindows, _ := e.client.Windows()
		ok, clickErr := e.client.Click(nav.ID)
		afterWindows, _ := e.client.Windows()
		opened := hasNewWindow(beforeWindows, afterWindows)

		next, snapshotErr := e.client.Snapshot("")
		if snapshotErr != nil && !opened {
			e.recordSkip(nav.ID, "leaf", "snapshot after navigation failed: "+snapshotErr.Error())
			continue
		}
		if (clickErr != nil || !ok) && !opened {
			e.recordSkip(nav.ID, "leaf", skipReason("click", clickErr, ok))
			continue
		}
		if snapshotErr != nil {
			next = fresh
		}
		beforeContent := extractRegion(PrepareTree(fresh), "Content")
		afterContent := extractRegion(PrepareTree(next), "Content")
		contentChanged := !sameControlShape(beforeContent, afterContent)
		// Window-only routes such as Enrollment must not inherit whatever
		// content happened to be behind the dialog and then reopen the dialog
		// during deferred content exploration.
		if opened && !contentChanged {
			afterContent.Children = nil
		}

		child := &Screen{
			ReachedVia: nav.ID,
			Kind:       "screen",
			Region:     "Content",
			Snapshot:   afterContent,
		}
		screen.Children = append(screen.Children, child)
		e.routes[child] = []routeStep{{kind: "click", id: nav.ID}}
		e.contexts[child] = "route:" + nav.ID
		e.screenCount++
		e.publishScreen(child)
		e.reportProgress()

		// Only windows absent before this exact action can belong beneath it.
		e.exploreNewWindows(child, depth, "", windowTypeStack, beforeWindows)
		if hasRegionContent(child.Snapshot, "Content") {
			children = append(children, navigationChild{screen: child})
		}
	}

	for _, child := range children {
		if e.screenCount >= e.opts.MaxScreens {
			return
		}
		if err := e.restoreScreen(child.screen, ""); err != nil {
			e.recordSkip(child.screen.ReachedVia, "leaf", "restore navigation route: "+err.Error())
			continue
		}
		e.explore(child.screen, depth+1, "", windowTypeStack)
	}
}

// restoreShellNavigation selects a visible tab whose options contain the exact
// value "Navigation". Some routes (notably VisualCasino Dispatch) select a
// search tab in the persistent left pane, which both hides every route and
// causes that selector to lose its inherited Navigation-region metadata.
func (e *Engine) restoreShellNavigation(snapshot uihooks.Node) bool {
	_ = e.client.FocusWindow("")
	tabs, _ := findCandidates(snapshot)
	for _, tab := range tabs {
		values, supported, err := e.client.Options(tab.ID)
		if err != nil || !supported {
			continue
		}
		for _, value := range values {
			if strings.EqualFold(strings.TrimSpace(value), "Navigation") {
				ok, setErr := e.client.Set(tab.ID, value)
				return setErr == nil && ok
			}
		}
	}
	return false
}

func (e *Engine) restoreScreen(screen *Screen, windowScope string) error {
	// A shell route may have left its persistent navigation pane on a
	// different mode (VisualCasino's Dispatch route selects "SIN Search" /
	// "DL Search" and hides the Navigation buttons). Deferred exploration of
	// an earlier route must first make those buttons visible again before its
	// click route can be replayed.
	if windowScope == "" && screen.Region == "Content" {
		e.restoreShellNavigation(e.root.Snapshot)
	}
	if err := e.client.FocusWindow(windowScope); err != nil {
		return err
	}
	for _, step := range e.routes[screen] {
		switch step.kind {
		case "click":
			ok, err := e.client.Click(step.id)
			if err != nil || !ok {
				return fmt.Errorf("%s: %s", step.id, skipReason("click", err, ok))
			}
		case "set":
			ok, err := e.client.Set(step.id, step.value)
			if err != nil || !ok {
				return fmt.Errorf("%s=%s: %s", step.id, step.value, skipReason("set", err, ok))
			}
		}
	}
	return nil
}

func appendRoute(route []routeStep, step routeStep) []routeStep {
	out := append([]routeStep(nil), route...)
	return append(out, step)
}

func (e *Engine) contextFor(screen *Screen) string {
	if context := e.contexts[screen]; context != "" {
		return context
	}
	return "root"
}

func (e *Engine) visitScope(screen *Screen, windowScope string) string {
	if screen.Region == "Content" {
		context := e.contextFor(screen)
		if separator := strings.IndexByte(context, '|'); separator >= 0 {
			context = context[:separator]
		}
		// Content actions belong to their navigation route, not every
		// intermediate tab/action state beneath it. A stable control path that
		// persists through Search tabs or Lost & Found editor tabs is the same
		// user command and should be explored once for that route. Keeping the
		// leading route context still allows the same ID on Alerts and Daily Log
		// to be explored independently.
		return windowScope + "|" + context
	}
	return windowScope
}

func (e *Engine) candidatesFor(screen *Screen, node uihooks.Node) (tabs, leaves []candidate) {
	tabs, leaves = findCandidates(node)
	if screen.Region == "" || screen.Region == "Application" {
		return tabs, leaves
	}
	filter := func(in []candidate) []candidate {
		out := in[:0]
		for _, candidate := range in {
			if candidate.Region == screen.Region || candidate.Region == "" {
				out = append(out, candidate)
			}
		}
		return out
	}
	return filter(tabs), filter(leaves)
}

func hasCandidateRegion(candidates []candidate, region string) bool {
	for _, candidate := range candidates {
		if candidate.Region == region {
			return true
		}
	}
	return false
}

func (e *Engine) snapshotForRegion(node uihooks.Node, windowScope, region string) uihooks.Node {
	prepared := PrepareTree(node)
	if region != "" && region != "Application" {
		return extractRegion(prepared, region)
	}
	return e.pruneAgainstStart(prepared, windowScope)
}

func extractRegion(root uihooks.Node, region string) uihooks.Node {
	root.Children = filterRegionChildren(root.Children, region)
	return root
}

func filterRegionChildren(children []uihooks.Node, region string) []uihooks.Node {
	out := make([]uihooks.Node, 0, len(children))
	for _, child := range children {
		child.Children = filterRegionChildren(child.Children, region)
		if child.Region == region || len(child.Children) > 0 {
			out = append(out, child)
		}
	}
	return out
}

func hasRegionContent(root uihooks.Node, region string) bool {
	for _, child := range root.Children {
		if child.Region == region || hasRegionContent(child, region) {
			return true
		}
	}
	return false
}

// exploreLeaves clicks every not-yet-visited, non-denylisted leaf candidate
// found in screen's *original* snapshot — a fixed list, deliberately not
// recomputed mid-pass — verifying against the freshest snapshot seen so far
// that each one still exists immediately before clicking it, and returns
// that freshest snapshot once the list is exhausted.
//
// Two failure modes had to be balanced here, found live crawling
// VisualCasino's "New Person": its own "New" menu item both opens a
// duplicate window (correctly cycle-guarded, see exploreOneWindow) *and*
// rebuilds the current form's own content as a side effect. Every candidate
// id captured before that click — every leaf tried after it, and every tab
// this screen had — came back "No element with id", 100% of the time, for
// every TabControl found in an entire crawl run: a stale *list*. The first
// fix attempt recomputed the candidate list fresh after every click instead
// of trusting a stale one — but that meant blindly clicking into whatever a
// leaf's *own resulting screen* happened to expose too, silently breaking
// the one-hop bound a leaf click is supposed to have (a real regression,
// caught by TestCrawl_LeafClicksDoNotRecurse). The fix here keeps the
// original fixed list (preserving the one-hop bound — nothing not found in
// screen's own snapshot is ever attempted) but re-validates each entry's
// mere *existence* against the latest known tree right before use, so a
// candidate invalidated by an earlier one in this same list is skipped
// cleanly instead of attempted-and-failing.
func (e *Engine) exploreLeaves(screen *Screen, depth int, windowScope string, windowTypeStack []string) uihooks.Node {
	_, leaves := e.candidatesFor(screen, screen.Snapshot)
	current := screen.Snapshot

	for _, l := range leaves {
		if e.screenCount >= e.opts.MaxScreens {
			break
		}

		dedupKey := e.visitScope(screen, windowScope) + "|click:" + l.ID
		if e.visited[dedupKey] {
			continue
		}

		if reason := denylistReason(e.denylist, l.ID, l.Label); reason != "" {
			e.visited[dedupKey] = true
			e.recordSkip(l.ID, "leaf", reason)
			continue
		}

		// Restore the semantic route before every sibling action. A previous
		// content command may have navigated within the same window, and merely
		// checking that a coincidentally-named control still exists is not enough
		// to prove we are acting on the intended screen.
		if err := e.restoreScreen(screen, windowScope); err != nil {
			e.recordSkip(l.ID, "leaf", "restore parent screen: "+err.Error())
			continue
		}

		// Re-snapshot immediately before the action. A restored tab or an
		// asynchronous view update can make the historical screen snapshot
		// stale even before this leaf pass begins.
		if fresh, err := e.client.Snapshot(""); err == nil {
			current = fresh
		}

		// l was found in screen's *original* snapshot — an earlier candidate
		// in this same fixed list may already have invalidated it (see this
		// method's doc comment). Checked against the freshest snapshot seen
		// so far, not screen.Snapshot, so this stays accurate as the loop
		// progresses. Deliberately still bounded to this original list
		// rather than rescanning current for whatever's there now: that was
		// tried and reverted (crawl_test.go's TestCrawl_LeafClicksDoNotRecurse)
		// — it silently started clicking into whatever a leaf's own target
		// screen exposed, breaking the one-hop bound a leaf click is
		// supposed to have.
		if !existsInSnapshot(current, l.ID) {
			e.visited[dedupKey] = true
			e.recordSkip(l.ID, "leaf", "skipped: no longer present — an earlier action on this screen changed the live tree")
			continue
		}

		beforeTree := PrepareTree(current)
		beforeWindows, beforeWindowsErr := e.client.Windows()
		e.visited[dedupKey] = true

		ok, clickErr := e.client.Click(l.ID)
		afterWindows, afterWindowsErr := e.client.Windows()
		next, snapshotErr := e.client.Snapshot("")
		opened := beforeWindowsErr == nil && afterWindowsErr == nil && hasNewWindow(beforeWindows, afterWindows)
		if windowScope != "" && beforeWindowsErr == nil && afterWindowsErr == nil &&
			windowInList(beforeWindows, windowScope) && !windowInList(afterWindows, windowScope) {
			// The action closed the window currently being explored. Snapshot now
			// targets whichever window the server fell back to (normally the main
			// shell), so accepting it would attach shell controls/tabs beneath the
			// closed dialog. Closing is terminal for this scope, not a new state.
			e.recordSkip(l.ID, "leaf", "closed the current window")
			return screen.Snapshot
		}
		// A modal or dispatcher-pumped action can time out at the click call
		// even though its window was successfully created. The window delta is
		// stronger evidence than the request error, so capture it under the
		// invoking control instead of losing it and misattributing it later.
		if (clickErr != nil || !ok) && !opened {
			e.recordSkip(l.ID, "leaf", skipReason("click", clickErr, ok))
			continue
		}
		if snapshotErr != nil && !opened {
			e.recordSkip(l.ID, "leaf", "snapshot after click failed: "+snapshotErr.Error())
			continue
		}
		if snapshotErr != nil {
			next = current
		} else {
			current = next
		}
		if beforeWindowsErr == nil && afterWindowsErr == nil &&
			!opened && sameControlShape(beforeTree, PrepareTree(next)) {
			e.recordSkip(l.ID, "leaf", "no user-facing control-tree change")
			continue
		}

		child := &Screen{ReachedVia: l.ID, Kind: "state", Region: screen.Region, Snapshot: e.snapshotForRegion(next, windowScope, screen.Region)}
		screen.Children = append(screen.Children, child)
		e.contexts[child] = e.contextFor(screen) + "|action:" + l.ID
		e.screenCount++
		e.publishScreen(child)
		e.reportProgress()
		// No recursion into *this* screen past a leaf click — but the click
		// may have opened a whole separate top-level window (a dialog or
		// modeless form the pipe's default root can't see at all), which is
		// exactly the kind of screen this crawl exists to find. Explore any
		// such window fully (same rules, recursively) and close it before
		// moving on, so at most one extra window is ever left open.
		e.exploreNewWindows(child, depth, windowScope, windowTypeStack, beforeWindows)

		// exploreNewWindows can itself take a real amount of wall-clock time
		// (focus, snapshot, explore, close, refocus) — during which this
		// screen's own content can keep changing asynchronously (found live:
		// even the snapshot taken immediately after the click, above, wasn't
		// always caught up yet). Re-sync current one more time here rather
		// than only right after the click, or every leaf checked later in
		// this same pass inherits a snapshot that's already stale again by
		// the time exploreNewWindows hands control back.
		if fresh, err := e.client.Snapshot(""); err == nil {
			current = fresh
		}
	}

	return current
}

func hasNewWindow(before, after []uihooks.WindowInfo) bool {
	known := make(map[string]bool, len(before))
	for _, w := range before {
		known[w.ID] = true
	}
	for _, w := range after {
		if !known[w.ID] {
			return true
		}
	}
	return false
}

func windowInList(windows []uihooks.WindowInfo, id string) bool {
	for _, window := range windows {
		if window.ID == id {
			return true
		}
	}
	return false
}

func (e *Engine) windowIsOpen(id string) bool {
	windows, err := e.client.Windows()
	return err == nil && windowInList(windows, id)
}

// sameControlShape deliberately ignores values/selection/enabled state. A
// button that only updates text or data did not navigate to another form or
// control surface and should remain a terminal control in the call tree.
func sameControlShape(a, b uihooks.Node) bool {
	if a.ActionID() != b.ActionID() || a.TypeName != b.TypeName || a.Role != b.Role || len(a.Children) != len(b.Children) {
		return false
	}
	for i := range a.Children {
		if !sameControlShape(a.Children[i], b.Children[i]) {
			return false
		}
	}
	return true
}

// existsInSnapshot reports whether id appears anywhere in node's subtree.
func existsInSnapshot(node uihooks.Node, id string) bool {
	if node.ActionID() == id {
		return true
	}
	for _, child := range node.Children {
		if existsInSnapshot(child, id) {
			return true
		}
	}
	return false
}

// exploreNewWindows checks for any top-level window/form that appeared as a
// side effect of the leaf click that produced parent (a dialog or modeless
// form — invisible to the pipe's default root, which only ever walks one
// fixed window) and, for each one not already seen, fully explores it (same
// denylist/tab/leaf rules as any other screen, via the normal recursive
// explore, so its own buttons/tabs are denylist-gated exactly like the main
// screen's) before closing it.
//
// Every open non-main window is closed here even if it was already visited —
// closing is idempotent from the crawl's perspective (CloseWindow no-ops on
// an unknown id) and matters more than the dedup: leaving more than one extra
// window open at a time is exactly the accumulation pattern that previously
// took down the whole app when the user closed one manually (see the WinForms
// Application.Run()-with-no-main-form behavior: the process exits once the
// last Application.OpenForms entry closes, regardless of whether the WPF
// main window is still open — invisible to that bookkeeping since it's not a
// Form). Exploring one window at a time and closing it immediately after
// keeps that count at zero or one, never more.
// windowScope is the window this call must leave focus pointed at when it
// returns — the window screen (or main root, "") that parent itself belongs
// to, NOT necessarily the main root. Getting this wrong is a real bug that
// shipped once already: exploreNewWindows always reset focus to "" (main),
// so when a leaf *inside* an already-opened window ("New Person") itself
// opened another window ("Contact Us / Feedback"), finishing that nested
// exploration jumped focus all the way back to main instead of back to "New
// Person" — every subsequent candidate on "New Person"'s own screen then
// resolved against the wrong live tree ("No element with id ..." for
// everything else on it), and a stray id collision against the main shell's
// own menu re-triggered "New Person" a second time from the wrong context.
//
// A second, related bug lived here too: Windows() lists every open non-main
// window, including windowScope itself when this call is running nested
// (from inside windowScope's own exploration, triggered by one of ITS leaf
// clicks opening yet another window) — windowScope is legitimately still
// open the whole time it's being explored, not "leftover". Without excluding
// it explicitly, this loop closed the very window it was called from midway
// through exploring it, the moment a leaf inside it opened a second window.
func (e *Engine) exploreNewWindows(parent *Screen, depth int, windowScope string, windowTypeStack []string, before []uihooks.WindowInfo) {
	if e.screenCount >= e.opts.MaxScreens {
		return
	}

	windows, err := e.client.Windows()
	if err != nil {
		// Best-effort: a window-list failure shouldn't abort the whole crawl,
		// but it does mean any window this click opened is left unexplored
		// (and unclosed) — same blind spot as before this feature existed.
		return
	}

	beforeIDs := make(map[string]bool, len(before))
	for _, w := range before {
		beforeIDs[w.ID] = true
	}

	for _, w := range windows {
		if w.IsMain || w.ID == windowScope {
			continue
		}
		// Windows that predated this exact action do not belong to it. This is
		// the attribution boundary that prevents an already-open New SIN Alert
		// from later appearing beneath Back, Forward, or another unrelated click.
		if beforeIDs[w.ID] {
			continue
		}
		e.ownedWindow[w.ID] = true

		if !e.visitedWindow[w.ID] {
			e.visitedWindow[w.ID] = true
			e.exploreOneWindow(parent, depth, windowTypeStack, w)
		}

		if _, err := e.client.CloseWindow(w.ID); err != nil {
			e.recordSkip(w.ID, "leaf", "close_window error: "+err.Error())
		}
	}

	// Retry cleanup only for windows this crawler previously opened. Never
	// close a pre-existing user window merely because it is visible to hooks.
	for _, w := range windows {
		if w.IsMain || w.ID == windowScope || !e.ownedWindow[w.ID] || !beforeIDs[w.ID] {
			continue
		}
		if _, err := e.client.CloseWindow(w.ID); err != nil {
			e.recordSkip(w.ID, "leaf", "close_window retry error: "+err.Error())
		}
	}

	// Focus may still be on a window we just closed; restore it to whatever
	// this call's caller was working against — windowScope is "" for the
	// main root and a window id when this is itself running nested inside
	// exploreOneWindow's own explore() call, so the rest of *that* screen's
	// own candidates keep resolving correctly instead of silently jumping to
	// the wrong tree.
	_ = e.client.FocusWindow(windowScope)
}

// exploreOneWindow always captures w as a screen (so its existence and
// controls are still recorded — genuinely useful information even when
// nothing inside it gets clicked), but only recurses into its own tabs/leaves
// when w.TypeName isn't already on windowTypeStack. Found live crawling
// VisualCasino: "New SIN Alert"'s own detail form has a toolbar button that
// opens another "New SIN Alert" — a real, distinct window each time, so neither
// dedup (keyed by control id, and every instance's ids are freshly identical
// positional ones anyway) nor the denylist (nothing about a "New" action
// looks dangerous) would ever stop it. Without this check that one action
// alone consumed the entire depth budget re-discovering the same screen
// (observed 5-6+ levels deep in one run) instead of anything genuinely new,
// and left that many windows simultaneously open at once — each level's
// window can't close until everything beneath it finishes exploring first.
//
// w.Framework other than "Wpf"/"WinForms" means UiHookServer found the
// window's HWND but couldn't resolve it to a managed control tree — a native
// common dialog (MessageBox, OpenFileDialog, ...) has no controls to walk at
// all (dotnet/UiHooks README's windows op). Nothing to focus, snapshot, or
// explore there: just record that it happened and let the caller
// (exploreNewWindows) close it, same as any other captured window.
func (e *Engine) exploreOneWindow(parent *Screen, depth int, windowTypeStack []string, w uihooks.WindowInfo) {
	if w.Framework != "Wpf" && w.Framework != "WinForms" {
		child := &Screen{ReachedVia: "window:" + windowLabel(w), Kind: "window", Snapshot: uihooks.Node{ID: w.Title, TypeName: w.TypeName}}
		parent.Children = append(parent.Children, child)
		e.contexts[child] = e.contextFor(parent) + "|window:" + w.TypeName
		e.screenCount++
		e.publishScreen(child)
		e.reportProgress()
		return
	}

	if err := e.client.FocusWindow(w.ID); err != nil {
		e.recordSkip(w.ID, "leaf", "focus_window error: "+err.Error())
		return
	}

	snap, err := e.client.Snapshot("")
	if err != nil {
		e.recordSkip(w.ID, "leaf", "snapshot of new window failed: "+err.Error())
		return
	}

	// w.ID (never "") rather than the enclosing windowScope: this screen
	// represents the newly opened window itself, always a different scope
	// from the main shell's root regardless of what opened it, so pruning
	// against root must never apply here either.
	child := &Screen{ReachedVia: "window:" + windowLabel(w), Kind: "window", Snapshot: e.pruneAgainstStart(PrepareTree(snap), w.ID)}
	parent.Children = append(parent.Children, child)
	e.contexts[child] = e.contextFor(parent) + "|window:" + w.TypeName
	e.screenCount++
	e.publishScreen(child)
	e.reportProgress()

	if containsString(windowTypeStack, w.TypeName) {
		e.recordSkip(w.ID, "leaf", "not explored further: already inside a window of the same type ("+w.TypeName+") — would reopen itself indefinitely")
		return
	}

	if depth+1 < e.opts.MaxDepth && e.screenCount < e.opts.MaxScreens {
		e.explore(child, depth+1, w.ID, append(windowTypeStack, w.TypeName))
	}
}

func containsString(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

func windowLabel(w uihooks.WindowInfo) string {
	if strings.TrimSpace(w.Title) != "" {
		return w.Title
	}
	return w.TypeName
}

// skipReason turns an action's (err, ok) outcome into a short diagnostic
// string for SkipRecord.Reason.
func skipReason(action string, err error, ok bool) string {
	if err != nil {
		return action + " error: " + err.Error()
	}
	if !ok {
		return action + " unsupported"
	}
	return action + " failed"
}

// findCandidates walks node's whole subtree (not just direct children) for
// TabControl-like containers and other clickable leaf-ish controls.
func findCandidates(node uihooks.Node) (tabs, leaves []candidate) {
	var walk func(n uihooks.Node, inheritedRegion string)
	walk = func(n uihooks.Node, inheritedRegion string) {
		region := n.Region
		if region == "" {
			region = inheritedRegion
		}
		// A real user can't click what they can't see or what's disabled —
		// found live crawling VisualCasino: SIN Alert's own toolbar has
		// Reply/Reply All buttons marked Visibility="Collapsed" (only shown
		// in a context the crawler never establishes), and Reply creates a
		// *new* SIN Alert. Without this check the crawler clicked them
		// anyway — exactly the self-recursive "New SIN Alert opens New SIN
		// Alert" chain the cycle guard (see exploreOneWindow) had to catch,
		// burning the whole leaf pass on a button nothing in the real app
		// would ever expose, before this screen's own tabs got a look in.
		if n.IsVisible && n.IsEnabled && !n.TemplatePart {
			switch {
			case isTabControl(n):
				tabs = append(tabs, candidate{ID: n.ActionID(), Region: region, SelectedValue: n.Value})
			case isLeafClickable(n):
				label := ""
				if n.Value != nil {
					label = *n.Value
				}
				leaves = append(leaves, candidate{ID: n.ActionID(), Label: label, Region: region})
			}
		}

		for _, child := range n.Children {
			walk(child, region)
		}
	}
	walk(node, node.Region)
	return tabs, leaves
}

func isTabControl(n uihooks.Node) bool {
	if n.Role != "" {
		return n.Role == "Tab"
	}
	return strings.Contains(n.TypeName, "TabControl")
}

func isLeafClickable(n uihooks.Node) bool {
	if n.Role != "" {
		return n.Role == "Button" || n.Role == "MenuItem"
	}
	typeName := n.TypeName
	// Toggle-style controls (including a ComboBox's internal drop-down arrow,
	// a ToggleButton template part that also matches "Button") don't reveal
	// new screens when clicked — they flip state, not navigate — so they're
	// excluded even though the substring match below would otherwise catch
	// them. RepeatButton is the same story: almost always a ScrollBar/Slider
	// increment/decrement arrow, not a real navigation control.
	for _, excluded := range [...]string{"ToggleButton", "CheckBox", "RadioButton", "RepeatButton"} {
		if strings.Contains(typeName, excluded) {
			return false
		}
	}
	for _, keyword := range [...]string{"Button", "MenuItem", "Hyperlink", "ToolStripButton"} {
		if strings.Contains(typeName, keyword) {
			return true
		}
	}
	return false
}

// denylistReason returns why a leaf candidate should not be clicked, or ""
// if it's fine to click. Two independent checks: a word-based denylist match,
// and a structural check for a trailing ellipsis.
func denylistReason(denylist []string, id, label string) string {
	if looksLikeDialogOpener(label) {
		return "denylisted (ends with \"...\" — opens a dialog)"
	}
	haystack := strings.ToLower(id + " " + label)
	for _, word := range denylist {
		if word == "" {
			continue
		}
		if strings.Contains(haystack, strings.ToLower(word)) {
			return "denylisted"
		}
	}
	return ""
}

// looksLikeDialogOpener reports whether label ends with an ellipsis ("..."
// or the single-character "…") — the standard Windows UX convention for
// "this opens a dialog that needs more input before anything happens", as
// opposed to a plain navigation action. Found the hard way: VisualCasino's
// "Change Password" menu item opens a modal ShowDialog() the same way its
// "Log Off" button's confirmation MessageBox does — and the app has dozens
// of similarly "..."-suffixed items (User Manager..., General Settings...,
// Daily Log Types..., ...) that are almost certainly the same pattern.
// Denylisting individual words can't keep up with that; this one structural
// signal catches the whole class of "opens a dialog" actions at once,
// regardless of what the dialog is called.
func looksLikeDialogOpener(label string) bool {
	trimmed := strings.TrimSpace(label)
	return strings.HasSuffix(trimmed, "...") || strings.HasSuffix(trimmed, "…")
}

func (e *Engine) publishScreen(screen *Screen) {
	if e.bus == nil {
		return
	}
	e.bus.Publish(event.Event{
		Type:  event.CrawlScreenDiscovered,
		Human: screen.ReachedVia,
		Total: e.screenCount,
	})
}

func (e *Engine) publishFinished(result *Result) {
	if e.bus == nil {
		return
	}
	e.bus.Publish(event.Event{
		Type:       event.CrawlFinished,
		Total:      result.ScreenCount,
		DurationMs: result.FinishedAt.Sub(result.StartedAt).Milliseconds(),
	})
}
