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
	ReachedVia string       `json:"reachedVia"` // "start", "<id>" (leaf click), or "<id>=<value>" (tab switch)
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
	skipped       []SkipRecord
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

	e.root = &Screen{ReachedVia: "start", Snapshot: AttachNearbyLabels(PruneTree(root))}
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
	ID    string // TabControl id for a "tab" candidate; the clickable node's id for a "leaf"
	Label string // display text used for denylist matching and ReachedVia labels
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
// This screen's own leaves are clicked *before* any of its tab values are
// switched to, and all of this screen's own tab values are switched to and
// recorded as children before recursing into any of them. Both halves of
// that ordering are load-bearing, for related but distinct reasons:
//
//   - Leaves before tabs: every pipe operation re-walks the *live* tree
//     fresh (dotnet/UiHooks README) — it doesn't remember screen.Snapshot.
//     A WPF TabControl only keeps its *currently selected* tab's content in
//     that live tree, so a leaf candidate found on this screen (e.g. a nav
//     button that only exists while a particular tab is selected) stops
//     existing the moment any of this screen's own tab values gets Set —
//     even before recursing anywhere. Found on a real app: 18 nav buttons
//     were only ever discovered, never clicked, because the tabs loop ran
//     first and switched away from the tab they lived on — every later
//     Click came back "no element with id" against the now-different live
//     tree.
//   - Deferred recursion into tab children: a persistent TabControl is
//     rediscovered on every screen underneath it (nothing removes it from
//     the tree). Recursing into a sibling immediately (depth-first) let
//     that nested screen's own tabs loop claim the *next* unvisited sibling
//     value for itself — before this loop got back around to it — chaining
//     every one of a single TabControl's own values N levels deep instead
//     of as N siblings at one level. On the same real app this consumed the
//     entire depth budget on one control's own tab list (11 search-criteria
//     tabs = 11 levels of depth) before anything past it got a turn either.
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

	// exploreLeaves re-derives candidates fresh after every single click
	// rather than trusting a list computed once up front — see its own doc
	// comment for why a *single* fixed list (the previous design here) isn't
	// safe even within the leaf pass itself, let alone by the time tabs are
	// reached. Its return value is the freshest live view available once
	// leaf processing is done, reused below instead of paying for another
	// round-trip.
	latest := e.exploreLeaves(screen, depth, windowScope, windowTypeStack)

	tabs, _ := findCandidates(latest)
	var tabChildren []*Screen
	current := latest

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
		optionsDedupKey := windowScope + "|tab-options:" + t.ID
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

			dedupKey := windowScope + "|tab:" + t.ID + "=" + value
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

			child := &Screen{ReachedVia: t.ID + "=" + value, Snapshot: e.pruneAgainstStart(AttachNearbyLabels(PruneTree(next)), windowScope)}
			screen.Children = append(screen.Children, child)
			e.screenCount++
			e.publishScreen(child)
			e.reportProgress()
			tabChildren = append(tabChildren, child)
		}
	}

	for _, child := range tabChildren {
		if e.screenCount >= e.opts.MaxScreens {
			return
		}
		e.explore(child, depth+1, windowScope, windowTypeStack)
	}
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
	_, leaves := findCandidates(screen.Snapshot)
	current := screen.Snapshot

	for _, l := range leaves {
		if e.screenCount >= e.opts.MaxScreens {
			break
		}

		dedupKey := windowScope + "|click:" + l.ID
		if e.visited[dedupKey] {
			continue
		}

		if reason := denylistReason(e.denylist, l.ID, l.Label); reason != "" {
			e.visited[dedupKey] = true
			e.recordSkip(l.ID, "leaf", reason)
			continue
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

		e.visited[dedupKey] = true

		ok, err := e.client.Click(l.ID)
		if err != nil || !ok {
			e.recordSkip(l.ID, "leaf", skipReason("click", err, ok))
			continue
		}

		next, err := e.client.Snapshot("")
		if err != nil {
			e.recordSkip(l.ID, "leaf", "snapshot after click failed: "+err.Error())
			continue
		}
		current = next

		child := &Screen{ReachedVia: l.ID, Snapshot: e.pruneAgainstStart(AttachNearbyLabels(PruneTree(next)), windowScope)}
		screen.Children = append(screen.Children, child)
		e.screenCount++
		e.publishScreen(child)
		e.reportProgress()
		// No recursion into *this* screen past a leaf click — but the click
		// may have opened a whole separate top-level window (a dialog or
		// modeless form the pipe's default root can't see at all), which is
		// exactly the kind of screen this crawl exists to find. Explore any
		// such window fully (same rules, recursively) and close it before
		// moving on, so at most one extra window is ever left open.
		e.exploreNewWindows(child, depth, windowScope, windowTypeStack)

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

// existsInSnapshot reports whether id appears anywhere in node's subtree.
func existsInSnapshot(node uihooks.Node, id string) bool {
	if node.ID == id {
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
func (e *Engine) exploreNewWindows(parent *Screen, depth int, windowScope string, windowTypeStack []string) {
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

	for _, w := range windows {
		if w.IsMain || w.ID == windowScope {
			continue
		}

		if !e.visitedWindow[w.ID] {
			e.visitedWindow[w.ID] = true
			e.exploreOneWindow(parent, depth, windowTypeStack, w)
		}

		if _, err := e.client.CloseWindow(w.ID); err != nil {
			e.recordSkip(w.ID, "leaf", "close_window error: "+err.Error())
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
		child := &Screen{ReachedVia: "window:" + windowLabel(w), Snapshot: uihooks.Node{ID: w.Title, TypeName: w.TypeName}}
		parent.Children = append(parent.Children, child)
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
	child := &Screen{ReachedVia: "window:" + windowLabel(w), Snapshot: e.pruneAgainstStart(AttachNearbyLabels(PruneTree(snap)), w.ID)}
	parent.Children = append(parent.Children, child)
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
	var walk func(n uihooks.Node)
	walk = func(n uihooks.Node) {
		// A real user can't click what they can't see or what's disabled —
		// found live crawling VisualCasino: SIN Alert's own toolbar has
		// Reply/Reply All buttons marked Visibility="Collapsed" (only shown
		// in a context the crawler never establishes), and Reply creates a
		// *new* SIN Alert. Without this check the crawler clicked them
		// anyway — exactly the self-recursive "New SIN Alert opens New SIN
		// Alert" chain the cycle guard (see exploreOneWindow) had to catch,
		// burning the whole leaf pass on a button nothing in the real app
		// would ever expose, before this screen's own tabs got a look in.
		if n.IsVisible && n.IsEnabled {
			switch {
			case isTabControlType(n.TypeName):
				tabs = append(tabs, candidate{ID: n.ID})
			case isLeafClickableType(n.TypeName):
				label := ""
				if n.Value != nil {
					label = *n.Value
				}
				leaves = append(leaves, candidate{ID: n.ID, Label: label})
			}
		}

		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(node)
	return tabs, leaves
}

func isTabControlType(typeName string) bool {
	return strings.Contains(typeName, "TabControl")
}

func isLeafClickableType(typeName string) bool {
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
