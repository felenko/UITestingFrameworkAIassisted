package crawl

import (
	"fmt"
	"strings"
	"testing"

	"github.com/felenko/uitest/internal/core/uihooks"
)

// fakeClient is a small scripted PipeClient: Snapshot always returns the
// node tree for the fake's "current state"; Set/Click look up a transition
// keyed by (current state, control id[=value]) and move to the next state on
// success, mirroring how a live UiHooks pipe reflects app state after an
// action. No live pipe or app is involved.
type fakeClient struct {
	current string
	nodes   map[string]uihooks.Node

	tabOptions map[string][]string // control id -> option values

	// setTransitions is keyed by "id=value" only (not current state): a real
	// TabControl's Set is an absolute action that succeeds regardless of
	// where the app currently is, same as a live control's SelectedItem
	// setter. clickTransitions, in contrast, models a click's effect as
	// depending on the current screen, since that's how one-shot navigation
	// buttons actually behave.
	setTransitions    map[string]string // "id=value" -> next state
	clickTransitions  map[string]string // "state|id" -> next state
	clickErrors       map[string]error  // optional error returned after applying transition/window side effects
	clickClosesWindow map[string]bool   // "state|id" closes the currently focused non-main window

	setCalls     map[string]int
	clickCalls   map[string]int
	optionsCalls map[string]int

	// clickOpensWindow models a click that opens a separate top-level window
	// (a dialog or modeless form) in addition to/instead of transitioning the
	// main screen — keyed the same way as clickTransitions ("state|id"),
	// valued with the WindowInfo to report from Windows() and the node-map
	// key its Snapshot should return once focused.
	clickOpensWindow map[string]fakeWindowOpen

	openWindows   map[string]uihooks.WindowInfo // window id -> info, excludes main
	windowCurrent map[string]string             // window id -> current node-map key
	focusedWindow string                        // "" = main
	closeCalls    map[string]int                // window id -> CloseWindow call count
	focusCalls    map[string]int                // window id (or "" for main) -> FocusWindow call count

	// closeNoOp models a window whose Close() reports success but doesn't
	// actually remove it (a real FormClosing handler can cancel) — lets
	// tests prove a window that's still open on a later check gets another
	// close attempt rather than being left alone just because it was already
	// explored once.
	closeNoOp map[string]bool

	// closeWindowSideEffect models the main screen's own content changing
	// asynchronously while a nested window (keyed by id) was being explored
	// — see CloseWindow.
	closeWindowSideEffect map[string]string
}

type fakeWindowOpen struct {
	Window uihooks.WindowInfo
	State  string // initial nodes[] key for this window once opened
}

func newFakeClient(start string, nodes map[string]uihooks.Node) *fakeClient {
	return &fakeClient{
		current:               start,
		nodes:                 nodes,
		tabOptions:            map[string][]string{},
		setTransitions:        map[string]string{},
		clickTransitions:      map[string]string{},
		clickErrors:           map[string]error{},
		clickClosesWindow:     map[string]bool{},
		setCalls:              map[string]int{},
		clickCalls:            map[string]int{},
		optionsCalls:          map[string]int{},
		clickOpensWindow:      map[string]fakeWindowOpen{},
		openWindows:           map[string]uihooks.WindowInfo{},
		windowCurrent:         map[string]string{},
		closeCalls:            map[string]int{},
		focusCalls:            map[string]int{},
		closeNoOp:             map[string]bool{},
		closeWindowSideEffect: map[string]string{},
	}
}

// state returns the node-map key the fake is logically "looking at": the
// main screen's current state, or the focused window's, mirroring how a
// live UiHooks pipe's ops all target whichever window was last focused.
func (f *fakeClient) state() string {
	if f.focusedWindow == "" {
		return f.current
	}
	return f.windowCurrent[f.focusedWindow]
}

func (f *fakeClient) setState(next string) {
	if f.focusedWindow == "" {
		f.current = next
	} else {
		f.windowCurrent[f.focusedWindow] = next
	}
}

func (f *fakeClient) Snapshot(string) (uihooks.Node, error) { return f.nodes[f.state()], nil }

func (f *fakeClient) Options(id string) ([]string, bool, error) {
	f.optionsCalls[id]++
	values, ok := f.tabOptions[id]
	return values, ok, nil
}

func (f *fakeClient) Set(id, value string) (bool, error) {
	f.setCalls[id+"="+value]++
	next, ok := f.setTransitions[id+"="+value]
	if !ok {
		return false, nil
	}
	f.setState(next)
	return true, nil
}

func (f *fakeClient) Click(id string) (bool, error) {
	f.clickCalls[id]++
	key := f.state() + "|" + id

	opened := false
	if open, ok := f.clickOpensWindow[key]; ok {
		f.openWindows[open.Window.ID] = open.Window
		f.windowCurrent[open.Window.ID] = open.State
		opened = true
	}
	if err := f.clickErrors[key]; err != nil {
		return false, err
	}
	if f.clickClosesWindow[key] && f.focusedWindow != "" {
		windowID := f.focusedWindow
		delete(f.openWindows, windowID)
		delete(f.windowCurrent, windowID)
		f.focusedWindow = ""
		return true, nil
	}

	if next, ok := f.clickTransitions[key]; ok {
		f.setState(next)
		return true, nil
	}
	// Opening a window is itself a supported click even when it leaves the
	// main screen's own state unchanged — a real modeless dialog click
	// doesn't necessarily alter what's still visible behind it.
	return opened, nil
}

func (f *fakeClient) Windows() ([]uihooks.WindowInfo, error) {
	windows := []uihooks.WindowInfo{{ID: "main", Title: "Main", TypeName: "Window", Framework: "Wpf", IsMain: true}}
	for _, w := range f.openWindows {
		windows = append(windows, w)
	}
	return windows, nil
}

func (f *fakeClient) FocusWindow(id string) error {
	f.focusCalls[id]++
	if id == "" || id == "main" {
		f.focusedWindow = ""
		return nil
	}
	if _, ok := f.openWindows[id]; !ok {
		return fmt.Errorf("fakeClient: no open window %q", id)
	}
	f.focusedWindow = id
	return nil
}

func (f *fakeClient) CloseWindow(id string) (bool, error) {
	f.closeCalls[id]++
	_, existed := f.openWindows[id]
	if !f.closeNoOp[id] {
		delete(f.openWindows, id)
		delete(f.windowCurrent, id)
		if f.focusedWindow == id {
			f.focusedWindow = ""
		}
	}
	// closeWindowSideEffect models the main screen's own content changing
	// asynchronously while a nested window was being explored — found live:
	// exploring a nested window (focus, snapshot, explore, close, refocus)
	// takes real wall-clock time, during which the screen that opened it can
	// keep changing in the background.
	if next, ok := f.closeWindowSideEffect[id]; ok {
		f.current = next
	}
	return existed, nil
}

func strPtr(s string) *string { return &s }

// node defaults to visible+enabled — matching the overwhelming common case in
// a real snapshot — so existing tests don't all need to spell that out. Use
// hiddenNode/disabledNode for the specific tests exercising that filtering.
func node(id, typeName string, value *string, children ...uihooks.Node) uihooks.Node {
	return uihooks.Node{ID: id, TypeName: typeName, Value: value, Children: children, IsVisible: true, IsEnabled: true}
}

func hiddenNode(id, typeName string, value *string, children ...uihooks.Node) uihooks.Node {
	n := node(id, typeName, value, children...)
	n.IsVisible = false
	return n
}

func disabledNode(id, typeName string, value *string, children ...uihooks.Node) uihooks.Node {
	n := node(id, typeName, value, children...)
	n.IsEnabled = false
	return n
}

func regionalNode(id, role, region string, value *string, children ...uihooks.Node) uihooks.Node {
	n := node(id, role, value, children...)
	n.Role = role
	n.Region = region
	n.IDUnique = true
	return n
}

func vcShell(content ...uihooks.Node) uihooks.Node {
	navigation := regionalNode("navButtonsPanel", "Group", "Navigation", nil,
		regionalNode("NavigationMode", "Tab", "Navigation", strPtr("Navigation")),
		regionalNode("Nav_Alerts", "Button", "Navigation", strPtr("Alerts")),
		regionalNode("Nav_Search", "Button", "Navigation", strPtr("Search")),
		regionalNode("Nav_Enrollment", "Button", "Navigation", strPtr("Enrollment")),
		regionalNode("Nav_DailyLog", "Button", "Navigation", strPtr("Daily Log")),
		regionalNode("Nav_Dispatch", "Button", "Navigation", strPtr("Dispatch")),
	)
	contentHost := regionalNode("contentHost", "Group", "Content", nil, content...)
	global := regionalNode("menuBarHost", "Toolbar", "Global", nil,
		regionalNode("Back", "Button", "Global", strPtr("Back")),
		regionalNode("Forward", "Button", "Global", strPtr("Forward")),
	)
	return regionalNode("MainShellWindow", "Window", "Application", nil, global, navigation, contentHost)
}

func vcShellSearchMode(content ...uihooks.Node) uihooks.Node {
	// Dispatch switches the persistent left pane away from Navigation. The
	// mode selector remains, but the route buttons disappear until it is set
	// back to "Navigation".
	navigation := regionalNode("navButtonsPanel", "Group", "Navigation", nil,
		// In the live app the selector is outside the hidden navButtonsPanel,
		// so search mode leaves it classified as Application even though its
		// "Navigation" option is how the shell must be recovered.
		regionalNode("NavigationMode", "Tab", "Application", strPtr("SIN Search")),
	)
	contentHost := regionalNode("contentHost", "Group", "Content", nil, content...)
	global := regionalNode("menuBarHost", "Toolbar", "Global", nil)
	return regionalNode("MainShellWindow", "Window", "Application", nil, global, navigation, contentHost)
}

func childReachedVia(parent *Screen, reachedVia string) *Screen {
	for _, child := range parent.Children {
		if child.ReachedVia == reachedVia {
			return child
		}
	}
	return nil
}

func TestCrawl_SemanticShellBuildsRoutesAndAttributesOnlyNewWindows(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"alerts": vcShell(
			regionalNode("CreateAlert", "Button", "Content", strPtr("Create SIN Alert")),
			regionalNode("EditAlert", "Button", "Content", strPtr("Edit SIN Alert")),
		),
		"search": vcShell(
			regionalNode("RunSearch", "Button", "Content", strPtr("Search")),
		),
		"results": vcShell(
			regionalNode("Results", "ListView", "Content", nil),
		),
		"daily": vcShell(
			regionalNode("NewDailyLog", "Button", "Content", strPtr("New Daily Log")),
		),
		"dispatch": vcShellSearchMode(
			regionalNode("DispatchResults", "ListView", "Content", nil),
		),
		"sinWindow":    regionalNode("SinAlertForm", "Window", "Application", nil),
		"personWindow": regionalNode("PersonForm", "Window", "Application", nil),
		"dailyWindow":  regionalNode("DailyLogForm", "Window", "Application", nil),
		"oldWindow":    regionalNode("ExistingForm", "Window", "Application", nil),
	}
	// Begin exactly where a previous VC crawl can leave the app: Dispatch's
	// search mode is selected and all Nav_* buttons are hidden. Run must
	// canonicalize the shell before it records/explores the root.
	client := newFakeClient("dispatch", nodes)
	for _, state := range []string{"alerts", "search", "results", "daily"} {
		client.clickTransitions[state+"|Nav_Alerts"] = "alerts"
		client.clickTransitions[state+"|Nav_Search"] = "search"
		client.clickTransitions[state+"|Nav_DailyLog"] = "daily"
		client.clickTransitions[state+"|Nav_Dispatch"] = "dispatch"
	}
	client.tabOptions["NavigationMode"] = []string{"Navigation"}
	client.setTransitions["NavigationMode=Navigation"] = "alerts"
	client.clickTransitions["search|RunSearch"] = "results"
	client.clickOpensWindow["alerts|CreateAlert"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "sin1", Title: "New SIN Alert", TypeName: "SinAlertForm", Framework: "WinForms"},
		State:  "sinWindow",
	}
	// Reproduce the live dispatcher-pump behavior: the request times out, but
	// the window is already open and must still be attached to CreateAlert.
	client.clickErrors["alerts|CreateAlert"] = fmt.Errorf("dispatcher timeout")
	client.clickOpensWindow["daily|NewDailyLog"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "daily1", Title: "New Daily Log", TypeName: "DailyLogForm", Framework: "WinForms"},
		State:  "dailyWindow",
	}
	client.clickOpensWindow["alerts|Nav_Enrollment"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "person1", Title: "New Person", TypeName: "PersonForm", Framework: "WinForms"},
		State:  "personWindow",
	}
	client.openWindows["old"] = uihooks.WindowInfo{ID: "old", Title: "Already Open", TypeName: "ExistingForm", Framework: "WinForms"}
	client.windowCurrent["old"] = "oldWindow"

	result, err := New(client, Options{MaxDepth: 4}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	alerts := childReachedVia(result.Root, "Nav_Alerts")
	search := childReachedVia(result.Root, "Nav_Search")
	enrollment := childReachedVia(result.Root, "Nav_Enrollment")
	daily := childReachedVia(result.Root, "Nav_DailyLog")
	dispatch := childReachedVia(result.Root, "Nav_Dispatch")
	if alerts == nil || search == nil || enrollment == nil || daily == nil || dispatch == nil {
		t.Fatalf("root routes = %v, want Alerts, Search, Enrollment, Daily Log, Dispatch", reachedViaList(result.Root))
	}
	create := childReachedVia(alerts, "CreateAlert")
	if create == nil || childReachedVia(create, "window:New SIN Alert") == nil {
		t.Fatalf("Alerts subtree = %+v, want CreateAlert -> window:New SIN Alert", alerts.Children)
	}
	if childReachedVia(search, "RunSearch") == nil {
		t.Fatalf("Search subtree = %+v, want RunSearch result state", search.Children)
	}
	if childReachedVia(enrollment, "window:New Person") == nil {
		t.Fatalf("Enrollment subtree = %+v, want window:New Person", enrollment.Children)
	}
	newDaily := childReachedVia(daily, "NewDailyLog")
	if newDaily == nil || childReachedVia(newDaily, "window:New Daily Log") == nil {
		t.Fatalf("Daily Log subtree = %+v, want NewDailyLog -> window:New Daily Log", daily.Children)
	}
	if client.clickCalls["Back"] != 0 || client.clickCalls["Forward"] != 0 {
		t.Fatalf("global history commands were clicked: Back=%d Forward=%d", client.clickCalls["Back"], client.clickCalls["Forward"])
	}
	if client.closeCalls["old"] != 0 {
		t.Fatalf("pre-existing window was closed %d times; crawler must not take ownership of it", client.closeCalls["old"])
	}
}

func TestCrawl_ContentControlsDedupAcrossStatesWithinRouteButNotAcrossRoutes(t *testing.T) {
	shared := func(route string) uihooks.Node {
		return vcShell(
			regionalNode("EditorTabs", "Tab", "Content", strPtr("General")),
			regionalNode("PersistentNew", "Button", "Content", strPtr("New")),
			regionalNode(route+"Marker", "ListView", "Content", nil),
		)
	}
	nodes := map[string]uihooks.Node{
		"alerts":        shared("Alerts"),
		"alertsGeneral": shared("AlertsGeneral"),
		"alertsNotes":   shared("AlertsNotes"),
		"daily":         shared("Daily"),
		"dailyGeneral":  shared("DailyGeneral"),
		"dailyNotes":    shared("DailyNotes"),
	}
	client := newFakeClient("alerts", nodes)
	for _, state := range []string{"alerts", "alertsGeneral", "alertsNotes", "daily", "dailyGeneral", "dailyNotes"} {
		client.clickTransitions[state+"|Nav_Alerts"] = "alerts"
		client.clickTransitions[state+"|Nav_DailyLog"] = "daily"
	}
	client.tabOptions["EditorTabs"] = []string{"General", "Notes"}
	// The fake's Set transitions are global, so use the Alerts states. It is
	// enough to prove descendants of one route do not repeat PersistentNew;
	// the separate Daily route still has its own visit scope and clicks it too.
	client.setTransitions["EditorTabs=General"] = "alertsGeneral"
	client.setTransitions["EditorTabs=Notes"] = "alertsNotes"
	client.clickTransitions["alerts|PersistentNew"] = "alerts"
	client.clickTransitions["alertsGeneral|PersistentNew"] = "alertsGeneral"
	client.clickTransitions["alertsNotes|PersistentNew"] = "alertsNotes"
	client.clickTransitions["daily|PersistentNew"] = "daily"

	result, err := New(client, Options{MaxDepth: 4}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if childReachedVia(result.Root, "Nav_Alerts") == nil || childReachedVia(result.Root, "Nav_DailyLog") == nil {
		t.Fatalf("root routes = %v, want Alerts and Daily Log", reachedViaList(result.Root))
	}
	if got := client.clickCalls["PersistentNew"]; got != 2 {
		t.Fatalf("PersistentNew clicks = %d, want once per route (2), not once per tab state", got)
	}
}

func TestCrawl_AutoRecursesIntoTabs(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("Tabs", "System.Windows.Controls.TabControl", nil),
			node("GhostTabs", "System.Windows.Controls.TabControl", nil), // no Options entry — must be skipped, not crash
		),
		"root/Home":    node("MainWindow", "Window", nil, node("Msg", "TextBlock", strPtr("home"))),
		"root/Reports": node("MainWindow", "Window", nil, node("Msg", "TextBlock", strPtr("reports"))),
	}
	client := newFakeClient("root", nodes)
	client.tabOptions["Tabs"] = []string{"Home", "Reports"}
	client.setTransitions["Tabs=Home"] = "root/Home"
	client.setTransitions["Tabs=Reports"] = "root/Reports"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if result.ScreenCount != 3 {
		t.Fatalf("ScreenCount = %d, want 3", result.ScreenCount)
	}
	if len(result.Root.Children) != 2 {
		t.Fatalf("len(Root.Children) = %d, want 2", len(result.Root.Children))
	}
	got := map[string]bool{}
	for _, c := range result.Root.Children {
		got[c.ReachedVia] = true
	}
	if !got["Tabs=Home"] || !got["Tabs=Reports"] {
		t.Fatalf("Root.Children ReachedVia = %v, want Tabs=Home and Tabs=Reports", got)
	}
}

func TestCrawl_EditorTabsAreCapturedBeforeButtonsCanExhaustScreenCap(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("OpenEditor", "Button", strPtr("New SIN Alert")),
		),
		"editor": node("Editor", "Window", nil,
			node("tcEditor", "System.Windows.Forms.TabControl", strPtr("General")),
			node("SpawnEditor", "Button", strPtr("New Person")),
		),
		"general": node("Editor", "Window", nil,
			node("tcEditor", "System.Windows.Forms.TabControl", strPtr("General")),
			node("GeneralField", "TextBox", nil),
			node("SpawnEditor", "Button", strPtr("New Person")),
		),
		"notes": node("Editor", "Window", nil,
			node("tcEditor", "System.Windows.Forms.TabControl", strPtr("Notes")),
			node("NotesGrid", "DataGridView", nil),
		),
		"editorAfterSpawn": node("Editor", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|OpenEditor"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "editor1", Title: "New SIN Alert", TypeName: "SinAlertForm", Framework: "WinForms"},
		State:  "editor",
	}
	client.tabOptions["tcEditor"] = []string{"General", "Notes"}
	client.setTransitions["tcEditor=General"] = "general"
	client.setTransitions["tcEditor=Notes"] = "notes"
	client.clickTransitions["general|SpawnEditor"] = "editorAfterSpawn"

	result, err := New(client, Options{MaxDepth: 4, MaxScreens: 5}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	open := childReachedVia(result.Root, "OpenEditor")
	if open == nil {
		t.Fatal("missing OpenEditor state")
	}
	editor := childReachedVia(open, "window:New SIN Alert")
	if editor == nil {
		t.Fatal("missing New SIN Alert window")
	}
	if childReachedVia(editor, "tcEditor=General") == nil || childReachedVia(editor, "tcEditor=Notes") == nil {
		t.Fatalf("editor children = %v, want General and Notes tab pages before the cap", reachedViaList(editor))
	}
	if client.clickCalls["SpawnEditor"] != 0 {
		t.Fatalf("SpawnEditor clicks = %d, want 0 because tab capture reached the cap first", client.clickCalls["SpawnEditor"])
	}
}

func TestFindCandidates_UsesUniquePathAndSkipsTemplateButtons(t *testing.T) {
	real := node("Open", "App.IconAction", strPtr("Open"))
	real.Path = "Main/Toolbar/Open[0]"
	real.Role = "Button"
	template := node("PART_DropDown", "System.Windows.Controls.Primitives.ToggleButton", nil)
	template.Path = "Main/Combo/PART_DropDown[0]"
	template.Role = "Button"
	template.TemplatePart = true
	tabsNode := node("SearchTabs", "App.SearchSelector", nil)
	tabsNode.Path = "Main/SearchTabs[1]"
	tabsNode.Role = "Tab"

	tabs, leaves := findCandidates(node("Main", "Window", nil, real, template, tabsNode))

	if len(leaves) != 1 || leaves[0].ID != real.Path {
		t.Fatalf("leaves = %+v, want only unique path %q", leaves, real.Path)
	}
	if len(tabs) != 1 || tabs[0].ID != tabsNode.Path {
		t.Fatalf("tabs = %+v, want unique path %q", tabs, tabsNode.Path)
	}
}

// TestCrawl_PersistentControlsActionedOnlyOnce reproduces a real bug found
// crawling VisualCasino: a shell-level control (a persistent "Release Notes"
// button, and the tab control itself) is present on every screen regardless
// of which tab is selected. With dedup scoped per-screen-path instead of
// globally, that button got reclicked once per discovered screen (a visible
// loop of it reopening), and the persistent TabControl caused combinatorial
// re-exploration of tab values already visited from a sibling screen.
func TestCrawl_PersistentControlsActionedOnlyOnce(t *testing.T) {
	shellNode := func(extra ...uihooks.Node) uihooks.Node {
		children := append([]uihooks.Node{
			node("Tabs", "System.Windows.Controls.TabControl", nil),
			node("btnReleaseNotes", "Button", strPtr("Release Notes")),
		}, extra...)
		return node("MainWindow", "Window", nil, children...)
	}
	nodes := map[string]uihooks.Node{
		"root":         shellNode(),
		"root/Home":    shellNode(node("Msg", "TextBlock", strPtr("home"))),
		"root/Reports": shellNode(node("Msg", "TextBlock", strPtr("reports"))),
		// Same persistent-shell premise as every other state here (btnReleaseNotes
		// doesn't navigate away, it's a toolbar action) — explore() re-snapshots
		// before exploring tabs (crawl.go), so this must still show Tabs for
		// Tabs=Home/Reports to be found at all.
		"root/ReleaseNotesOpened": shellNode(),
	}
	client := newFakeClient("root", nodes)
	client.tabOptions["Tabs"] = []string{"Home", "Reports"}
	client.setTransitions["Tabs=Home"] = "root/Home"
	client.setTransitions["Tabs=Reports"] = "root/Reports"
	// Leaves are processed before this screen's own tab values are switched
	// to (see explore's doc comment: a live pipe click targets the *current*
	// tree, and tab-switching this screen's TabControl would otherwise make
	// btnReleaseNotes stop existing before its own turn comes up) — so the
	// click happens while the fake's state is still "root".
	client.clickTransitions["root|btnReleaseNotes"] = "root/ReleaseNotesOpened"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnReleaseNotes"] != 1 {
		t.Fatalf("btnReleaseNotes was clicked %d times, want exactly 1 (persistent control must not be reclicked per-screen)", client.clickCalls["btnReleaseNotes"])
	}
	if client.setCalls["Tabs=Home"] != 2 {
		t.Fatalf("Tabs=Home was set %d times, want 2 (discover, then restore before exploring)", client.setCalls["Tabs=Home"])
	}
	if client.setCalls["Tabs=Reports"] != 2 {
		t.Fatalf("Tabs=Reports was set %d times, want 2 (discover, then restore before exploring)", client.setCalls["Tabs=Reports"])
	}

	var countReleaseNotesScreens func(s *Screen) int
	countReleaseNotesScreens = func(s *Screen) int {
		n := 0
		if s.ReachedVia == "btnReleaseNotes" {
			n++
		}
		for _, c := range s.Children {
			n += countReleaseNotesScreens(c)
		}
		return n
	}
	if got := countReleaseNotesScreens(result.Root); got != 0 {
		t.Fatalf("found %d screens reached via btnReleaseNotes, want 0 (it changes no user-facing control structure)", got)
	}
}

// TestCrawl_DenylistBlocksLogOff reproduces a real incident: crawling
// VisualCasino, a click on its "Log Off" toolbar button/menu item (real
// source: MainMenuBar.cs's DoLogOff, which shows a Yes/No MessageBox
// confirmation before logging off) ended the session anyway — the pipe died
// mid-crawl ("uihooks: pipe closed by server"). "logout"/"sign out" were
// already denylisted, but "logoff"/"log off" are not substrings of those, so
// they slipped through. Checked with both a space (matches the real label
// "Log Off") and without (matches an id-style "LogOff").
func TestCrawl_DenylistBlocksLogOff(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("ToolStripButton[13]", "System.Windows.Forms.ToolStripButton", strPtr("Log Off")),
			node("LogOffMenuItem", "System.Windows.Forms.ToolStripMenuItem", strPtr("LogOff")),
		),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|ToolStripButton[13]"] = "root/LoggedOff"
	client.clickTransitions["root|LogOffMenuItem"] = "root/LoggedOff"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["ToolStripButton[13]"] != 0 {
		t.Fatalf("the \"Log Off\" button was clicked %d times, want 0 (denylisted)", client.clickCalls["ToolStripButton[13]"])
	}
	if client.clickCalls["LogOffMenuItem"] != 0 {
		t.Fatalf("the \"LogOff\" menu item was clicked %d times, want 0 (denylisted)", client.clickCalls["LogOffMenuItem"])
	}
	if len(result.Root.Children) != 0 {
		t.Fatalf("Root.Children = %+v, want none — both candidates are Log Off variants and must be skipped", result.Root.Children)
	}
}

// TestCrawl_DenylistBlocksDialogOpenersByEllipsis reproduces a second real
// incident from the same crawl: "Change Password" (no ellipsis, so it needed
// its own explicit denylist word too) opens a modal ChangePasswordForm via
// ShowDialog() — the exact same blocking-dialog shape as "Log Off"'s
// MessageBox confirmation. VisualCasino has dozens of similarly
// "..."-suffixed menu items (User Manager..., General Settings..., Daily Log
// Types..., ...) that are almost certainly the same pattern; the trailing
// ellipsis is the general, structural signal that catches all of them
// without needing to name each one.
func TestCrawl_DenylistBlocksDialogOpenersByEllipsis(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("tsmiUserManager", "System.Windows.Forms.ToolStripMenuItem", strPtr("User Manager...")),
			node("tsmiEllipsisChar", "System.Windows.Forms.ToolStripMenuItem", strPtr("General Settings…")), // single-char "…"
			node("changePasswordMenuItem", "System.Windows.Forms.ToolStripMenuItem", strPtr("Change Password")),
			node("restartMenuItem", "System.Windows.Forms.ToolStripMenuItem", strPtr("Restart Visual Casino 8")),
			node("btnDailyLog", "System.Windows.Forms.ToolStripButton", strPtr("Daily Log")), // no ellipsis — must stay clickable
		),
		"root/DailyLog": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnDailyLog"] = "root/DailyLog"
	// No transitions registered for the dialog-openers — if the engine tries
	// to click any of them, Click() returns unsupported and the test below
	// would still catch it via clickCalls, but registering none means a
	// wrongful click would also fail loudly rather than silently "succeed".

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, id := range []string{"tsmiUserManager", "tsmiEllipsisChar", "changePasswordMenuItem", "restartMenuItem"} {
		if client.clickCalls[id] != 0 {
			t.Fatalf("%s was clicked %d times, want 0 (dialog-opener, must be denylisted)", id, client.clickCalls[id])
		}
	}
	if client.clickCalls["btnDailyLog"] != 1 {
		t.Fatalf("btnDailyLog was clicked %d times, want 1 (plain navigation, no ellipsis, must not be caught)", client.clickCalls["btnDailyLog"])
	}
	if len(result.Root.Children) != 1 || result.Root.Children[0].ReachedVia != "btnDailyLog" {
		t.Fatalf("Root.Children = %+v, want exactly one child reached via btnDailyLog", result.Root.Children)
	}
}

func TestCrawl_DenylistBlocksLeafClicks(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnDelete", "System.Windows.Controls.Button", strPtr("Delete All")),
			node("btnDetails", "System.Windows.Controls.Button", strPtr("View Details")),
		),
		"root/Deleted": node("MainWindow", "Window", nil),
		"root/Details": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnDelete"] = "root/Deleted"
	client.clickTransitions["root|btnDetails"] = "root/Details"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnDelete"] != 0 {
		t.Fatalf("btnDelete was clicked %d times, want 0 (denylisted)", client.clickCalls["btnDelete"])
	}
	if client.clickCalls["btnDetails"] != 1 {
		t.Fatalf("btnDetails was clicked %d times, want 1", client.clickCalls["btnDetails"])
	}
	if len(result.Root.Children) != 1 || result.Root.Children[0].ReachedVia != "btnDetails" {
		t.Fatalf("Root.Children = %+v, want exactly one child reached via btnDetails", result.Root.Children)
	}
}

func TestCrawl_RecordsWhySkippedCandidatesWereNotExplored(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnDelete", "System.Windows.Controls.Button", strPtr("Delete All")),
			node("btnBroken", "System.Windows.Controls.Button", strPtr("Broken")),
			node("GhostTabs", "System.Windows.Controls.TabControl", nil), // no Options entry registered — options call comes back unsupported
		),
	}
	client := newFakeClient("root", nodes)
	// btnBroken has no clickTransitions entry at all, so the fake's Click
	// returns ok=false — modeling a real click that came back unsupported.

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	byID := map[string]SkipRecord{}
	for _, s := range result.Skipped {
		byID[s.ID] = s
	}

	deleteSkip, ok := byID["btnDelete"]
	if !ok || deleteSkip.Kind != "leaf" || deleteSkip.Reason != "denylisted" {
		t.Fatalf("btnDelete skip record = %+v (found=%v), want {Kind:leaf Reason:denylisted}", deleteSkip, ok)
	}

	brokenSkip, ok := byID["btnBroken"]
	if !ok || brokenSkip.Kind != "leaf" || brokenSkip.Reason != "click unsupported" {
		t.Fatalf("btnBroken skip record = %+v (found=%v), want {Kind:leaf Reason:\"click unsupported\"}", brokenSkip, ok)
	}

	tabsSkip, ok := byID["GhostTabs"]
	if !ok || tabsSkip.Kind != "tab" || tabsSkip.Reason != "options unsupported" {
		t.Fatalf("GhostTabs skip record = %+v (found=%v), want {Kind:tab Reason:\"options unsupported\"}", tabsSkip, ok)
	}
}

func TestCrawl_DedupesRepeatedCandidateID(t *testing.T) {
	// A duplicate id within one screen's tree (UiHooks explicitly allows this —
	// "the later one in walk order wins") must still be clicked at most once.
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnDetails", "Button", strPtr("View Details")),
			node("btnDetails", "Button", strPtr("View Details")),
		),
		"root/Details": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnDetails"] = "root/Details"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnDetails"] != 1 {
		t.Fatalf("btnDetails was clicked %d times, want 1", client.clickCalls["btnDetails"])
	}
	if len(result.Root.Children) != 1 {
		t.Fatalf("len(Root.Children) = %d, want 1", len(result.Root.Children))
	}
}

func TestCrawl_LeafClicksDoNotRecurse(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root":   node("MainWindow", "Window", nil, node("btnOpen", "Button", strPtr("Open"))),
		"opened": node("MainWindow", "Window", nil, node("btnNested", "Button", strPtr("Nested"))),
		"never":  node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnOpen"] = "opened"
	client.clickTransitions["opened|btnNested"] = "never"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnNested"] != 0 {
		t.Fatalf("btnNested was clicked %d times, want 0 (leaf clicks must not recurse)", client.clickCalls["btnNested"])
	}
	if len(result.Root.Children) != 1 || len(result.Root.Children[0].Children) != 0 {
		t.Fatalf("Root.Children = %+v, want one childless child", result.Root.Children)
	}
}

// TestCrawl_SiblingTabValuesStaySiblingsNotNested reproduces the real bug
// found crawling VisualCasino: a single persistent TabControl with many
// sibling values (there, 11 search-criteria tabs) was chaining every value
// one level deeper than the last — T0 discovers T1 discovers T2 discovers
// T3... — because each nested screen's own tabs loop raced the parent's
// loop to claim the next unvisited sibling. That burned the entire depth
// budget on one control's own option list before anything past it —
// including the parent screen's own leaf buttons — ever got a turn. With a
// tight MaxDepth, this test proves all N sibling values land as direct
// children of the screen that discovered them, and the screen's own leaf
// candidate still gets explored regardless of how many tab siblings exist.
func TestCrawl_SiblingTabValuesStaySiblingsNotNested(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("Tabs", "System.Windows.Controls.TabControl", strPtr("T0")),
			node("btnLeaf", "Button", strPtr("Nav Item")),
		),
	}
	client := newFakeClient("root", nodes)
	values := []string{"T0", "T1", "T2", "T3", "T4"}
	client.tabOptions["Tabs"] = values
	for _, v := range values {
		state := "root/" + v
		// Every resulting screen still shows the same persistent TabControl
		// (nothing removes it from the tree), same as a real always-visible
		// shell nav — this is what let the old code race to claim siblings.
		children := []uihooks.Node{node("Tabs", "System.Windows.Controls.TabControl", strPtr(v))}
		if v == "T0" {
			children = append(children, node("btnLeaf", "Button", strPtr("Nav Item")))
		}
		nodes[state] = node("MainWindow", "Window", nil, children...)
		client.setTransitions["Tabs="+v] = state
	}
	// btnLeaf is processed after the tabs-collection loop has already run
	// all 5 Set calls, leaving the fake's state at "root/T4" (the last
	// value in the slice) — a real click targets btnLeaf by id regardless
	// of which tab is currently selected, so register from there too.
	client.clickTransitions["root|btnLeaf"] = "root/leaf-opened"
	client.clickTransitions["root/T0|btnLeaf"] = "root/leaf-opened"
	// Same "nothing removes the persistent TabControl from the tree" theme
	// as every other state here — explore() re-snapshots before exploring
	// tabs (crawl.go), so if btnLeaf's own target screen didn't keep Tabs
	// around, that fresh look would correctly find nothing left to explore;
	// this fixture is specifically the case where it's still there.
	nodes["root/leaf-opened"] = node("MainWindow", "Window", nil, node("Tabs", "System.Windows.Controls.TabControl", nil))

	result, err := New(client, Options{MaxDepth: 2}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(result.Root.Children) != 6 {
		t.Fatalf("Root has %d direct children, want 6 (5 tab siblings + btnLeaf) — got %v", len(result.Root.Children), reachedViaList(result.Root))
	}
	for _, v := range values {
		wantSets := 2
		if v == "T0" {
			wantSets++ // restore the root's initially selected page before btnLeaf
		}
		if client.setCalls["Tabs="+v] != wantSets {
			t.Fatalf("Tabs=%s was set %d times, want %d", v, client.setCalls["Tabs="+v], wantSets)
		}
		var found bool
		for _, c := range result.Root.Children {
			if c.ReachedVia == "Tabs="+v {
				found = true
			}
		}
		if !found {
			t.Fatalf("Tabs=%s not found as a direct child of root (got %v) — sibling values must not nest inside each other", v, reachedViaList(result.Root))
		}
	}
	if client.clickCalls["btnLeaf"] != 1 {
		t.Fatalf("btnLeaf was clicked %d times, want exactly 1 — it must not be starved by however many tab siblings exist", client.clickCalls["btnLeaf"])
	}
}

func TestCrawl_RestoresEachTabBeforeExploringItsControls(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("Main", "Window", nil, node("Tabs", "System.Windows.Controls.TabControl", nil)),
		"A": node("Main", "Window", nil,
			node("Tabs", "System.Windows.Controls.TabControl", nil),
			node("OpenA", "Button", strPtr("Open A"))),
		"B": node("Main", "Window", nil,
			node("Tabs", "System.Windows.Controls.TabControl", nil),
			node("OpenB", "Button", strPtr("Open B"))),
		"afterA": node("Main", "Window", nil),
		"afterB": node("Main", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.tabOptions["Tabs"] = []string{"A", "B"}
	client.setTransitions["Tabs=A"] = "A"
	client.setTransitions["Tabs=B"] = "B"
	client.clickTransitions["A|OpenA"] = "afterA"
	client.clickTransitions["B|OpenB"] = "afterB"

	_, err := New(client, Options{MaxDepth: 2}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["OpenA"] != 1 || client.clickCalls["OpenB"] != 1 {
		t.Fatalf("tab leaf clicks = A:%d B:%d, want each once", client.clickCalls["OpenA"], client.clickCalls["OpenB"])
	}
}

func reachedViaList(s *Screen) []string {
	out := make([]string, len(s.Children))
	for i, c := range s.Children {
		out[i] = c.ReachedVia
	}
	return out
}

// Tab discovery runs before leaves so editor windows cannot exhaust the
// budget first, but the initially selected page must be restored afterward;
// otherwise controls found on that page disappear from the live WPF tree.
func TestCrawl_RestoresInitiallySelectedTabBeforeClickingPageLeaf(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("Tabs", "System.Windows.Controls.TabControl", strPtr("General")),
			node("navBtn", "Button", strPtr("Alerts")),
		),
		"root/Other":  node("MainWindow", "Window", nil),
		"root/opened": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.tabOptions["Tabs"] = []string{"General", "Other"}
	client.setTransitions["Tabs=General"] = "root"
	client.setTransitions["Tabs=Other"] = "root/Other"
	client.clickTransitions["root|navBtn"] = "root/opened" // only valid while still on "root"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["navBtn"] != 1 {
		t.Fatalf("navBtn was clicked %d times, want exactly 1", client.clickCalls["navBtn"])
	}
	found := false
	for _, c := range result.Root.Children {
		if c.ReachedVia == "navBtn" {
			found = true
		}
	}
	if !found {
		t.Fatalf("navBtn never became a screen (got children %v) — it must be clicked while still valid, before Tabs=Other switches it away", reachedViaList(result.Root))
	}
}

// A leaf may rebuild an editor and remove its TabControl. The tab pages must
// already have been captured before that destructive navigation gets a turn.
func TestCrawl_CapturesTabsBeforeLeafInvalidatesTheScreen(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnNew", "Button", strPtr("New")),
			node("Tabs", "System.Windows.Controls.TabControl", strPtr("General")),
		),
		"audit":         node("MainWindow", "Window", nil, node("AuditGrid", "DataGrid", nil)),
		"root/afterNew": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnNew"] = "root/afterNew"
	client.tabOptions["Tabs"] = []string{"General", "Audit Log"}
	client.setTransitions["Tabs=General"] = "root"
	client.setTransitions["Tabs=Audit Log"] = "audit"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if childReachedVia(result.Root, "Tabs=General") == nil || childReachedVia(result.Root, "Tabs=Audit Log") == nil {
		t.Fatalf("root children = %v, want both tab pages captured before btnNew", reachedViaList(result.Root))
	}
	if client.clickCalls["btnNew"] != 1 {
		t.Fatalf("btnNew clicks = %d, want 1 after tab capture", client.clickCalls["btnNew"])
	}
}

// TestCrawl_LaterStaleLeafInSameOriginalListIsSkippedNotClicked combines both
// invariants exploreLeaves has to hold at once (crawl.go's doc comment on it
// explains the tension): btnNew invalidates the screen the same way as
// above, but here it's a *second leaf in the same original list* (btnOther,
// found in tree order after btnNew) that would go stale, not a tab. Proves
// two things simultaneously: btnOther is skipped cleanly, with a reason,
// rather than clicked against a live tree where it no longer exists — and
// btnNew's own target screen is still bounded to exactly one hop, not
// explored further, preserving TestCrawl_LeafClicksDoNotRecurse's guarantee.
func TestCrawl_LaterStaleLeafInSameOriginalListIsSkippedNotClicked(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnNew", "Button", strPtr("New")),
			node("btnOther", "Button", strPtr("Other")),
		),
		// btnNew's own click rebuilds the screen in place (same window
		// stays focused, per the real VC8 bug this reproduces) — btnOther
		// is genuinely gone afterward, and this target screen has nothing
		// else on it either, so "one hop only" is unambiguous here.
		"root/afterNew": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnNew"] = "root/afterNew"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnOther"] != 0 {
		t.Fatalf("btnOther was clicked %d times, want 0 — it no longer existed on root after btnNew rebuilt the screen", client.clickCalls["btnOther"])
	}

	var gotSkipReason string
	for _, sk := range result.Skipped {
		if sk.ID == "btnOther" {
			gotSkipReason = sk.Reason
		}
	}
	if gotSkipReason == "" {
		t.Fatalf("btnOther was not recorded as skipped at all (Skipped = %+v)", result.Skipped)
	}

	if len(result.Root.Children) != 1 || result.Root.Children[0].ReachedVia != "btnNew" {
		t.Fatalf("Root.Children = %+v, want exactly one child reached via btnNew — btnNew's own target screen must not be explored further", reachedViaList(result.Root))
	}
	if len(result.Root.Children[0].Children) != 0 {
		t.Fatalf("btnNew's screen has %d children, want 0 — one hop only", len(result.Root.Children[0].Children))
	}
}

// TestCrawl_StaleLeafCausedByNestedWindowExplorationIsSkipped reproduces a
// real incident crawling VisualCasino: exploreLeaves' existence check
// (TestCrawl_LaterStaleLeafInSameOriginalListIsSkippedNotClicked) only
// re-synced its view of the live tree right after a leaf's own click+
// snapshot — but a leaf that *also* opens a nested window sends exploreLeaves
// into exploreNewWindows next (focus, snapshot, explore, close, refocus),
// which takes real wall-clock time. The screen's own content kept changing
// asynchronously during that window, and every leaf checked afterward was
// still being compared against a snapshot from *before* exploreNewWindows
// ran — stale again despite the earlier fix, confirmed live as the exact
// same "No element with id" pattern the existence check was supposed to
// have already eliminated. This proves current gets re-synced one more time
// after exploreNewWindows returns, not just after the click itself.
func TestCrawl_StaleLeafCausedByNestedWindowExplorationIsSkipped(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnOpenNested", "Button", strPtr("Open")),
			node("btnLater", "Button", strPtr("Later")),
		),
		"dlg/state": node("SomeForm", "Window", nil),
		// root's content changes only once dlg (opened by btnOpenNested) is
		// closed — simulating the async change completing sometime during
		// that nested exploration, not immediately after btnOpenNested's own
		// click+snapshot.
		"root/afterAsync": node("MainWindow", "Window", nil, node("btnOpenNested", "Button", strPtr("Open"))),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnOpenNested"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "dlg", Title: "Some Form", TypeName: "SomeForm", Framework: "WinForms"},
		State:  "dlg/state",
	}
	client.closeWindowSideEffect["dlg"] = "root/afterAsync"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnLater"] != 0 {
		t.Fatalf("btnLater was clicked %d times, want 0 — root's content changed while dlg was being explored, after the click+snapshot that immediately followed btnOpenNested's own click", client.clickCalls["btnLater"])
	}

	var gotSkipReason string
	for _, sk := range result.Skipped {
		if sk.ID == "btnLater" {
			gotSkipReason = sk.Reason
		}
	}
	if gotSkipReason == "" {
		t.Fatalf("btnLater was not recorded as skipped at all (Skipped = %+v)", result.Skipped)
	}
}

// TestCrawl_PersistentTabControlOptionsAttemptedOnlyOnce reproduces a real
// incident crawling VisualCasino: DispatchSearchForm (with its own
// tabControl2) is a persistent widget on the main shell, present and
// rediscovered on every single nav-tab screen (Navigation, SIN Search, DL
// Search, ...), not something that opened just for one of them. Its
// Options() succeeded the first time it was found, but nothing deduped the
// Options() call itself (only Set() was deduped, per value) — so it was
// attempted again on every later screen that rediscovered the same control,
// each one failing "No element with id" (confirmed live: 12 repeated
// failures for the one control). Proves Options() for a given control id is
// now attempted exactly once, ever, regardless of how many different
// sibling screens rediscover it.
func TestCrawl_PersistentTabControlOptionsAttemptedOnlyOnce(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("Tabs", "System.Windows.Controls.TabControl", nil),
		),
		"root/T0": node("MainWindow", "Window", nil,
			node("PersistentTabs", "System.Windows.Controls.TabControl", nil),
		),
		"root/T1": node("MainWindow", "Window", nil,
			node("PersistentTabs", "System.Windows.Controls.TabControl", nil),
		),
		"root/T0/State1": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.tabOptions["Tabs"] = []string{"T0", "T1"}
	client.setTransitions["Tabs=T0"] = "root/T0"
	client.setTransitions["Tabs=T1"] = "root/T1"
	client.tabOptions["PersistentTabs"] = []string{"State1"}
	client.setTransitions["PersistentTabs=State1"] = "root/T0/State1"

	if _, err := New(client, Options{}, nil).Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.optionsCalls["PersistentTabs"] != 1 {
		t.Fatalf("Options(PersistentTabs) called %d times, want exactly 1 — it's the same persistent control rediscovered on both T0 and T1's screens", client.optionsCalls["PersistentTabs"])
	}
}

func TestCrawl_RespectsMaxDepth(t *testing.T) {
	// A chain of TabControls, one level deeper each time, forever — only
	// MaxDepth should stop it. Each level gets its own control id (as
	// distinct real TabControl instances on distinct screens would have)
	// since the fake's Set is unconditional/absolute, same as a live
	// TabControl's Set — it doesn't matter what the "current state" was.
	const chainLen = 6
	nodes := map[string]uihooks.Node{}
	for i := 0; i < chainLen; i++ {
		tabID := fmt.Sprintf("Next%d", i)
		nodes[fmt.Sprintf("s%d", i)] = node("MainWindow", "Window", nil, node(tabID, "TabControl", nil))
	}

	client := newFakeClient("s0", nodes)
	for i := 0; i < chainLen-1; i++ {
		tabID := fmt.Sprintf("Next%d", i)
		client.tabOptions[tabID] = []string{"Go"}
		client.setTransitions[tabID+"=Go"] = fmt.Sprintf("s%d", i+1)
	}

	result, err := New(client, Options{MaxDepth: 2}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if result.ScreenCount != 3 {
		t.Fatalf("ScreenCount = %d, want 3 (root + 2 levels)", result.ScreenCount)
	}
	if len(result.Root.Children) != 1 || len(result.Root.Children[0].Children) != 1 {
		t.Fatalf("expected exactly 2 levels of children, got %+v", result.Root)
	}
	if len(result.Root.Children[0].Children[0].Children) != 0 {
		t.Fatalf("depth cap did not stop recursion: found a 3rd level")
	}
}

func TestCrawl_IgnoresToggleStyleTemplateParts(t *testing.T) {
	// A ComboBox's internal drop-down arrow is a System.Windows.Controls.Primitives.ToggleButton
	// — its TypeName contains "Button" but clicking it only opens/closes the
	// dropdown, revealing no new screen, so it must not be treated as a leaf candidate.
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("Combo/ToggleButton[1]", "System.Windows.Controls.Primitives.ToggleButton", nil),
			node("chkActive", "System.Windows.Forms.CheckBox", strPtr("True")),
			node("optDealer", "System.Windows.Controls.RadioButton", strPtr("False")),
			node("btnReal", "System.Windows.Controls.Button", strPtr("Open")),
		),
		"root/btnReal": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnReal"] = "root/btnReal"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, id := range []string{"Combo/ToggleButton[1]", "chkActive", "optDealer"} {
		if client.clickCalls[id] != 0 {
			t.Fatalf("%s was clicked %d times, want 0 (toggle-style, not navigational)", id, client.clickCalls[id])
		}
	}
	if len(result.Root.Children) != 1 || result.Root.Children[0].ReachedVia != "btnReal" {
		t.Fatalf("Root.Children = %+v, want exactly one child reached via btnReal", result.Root.Children)
	}
}

// TestCrawl_SkipsHiddenAndDisabledCandidates reproduces a real incident
// crawling VisualCasino: SIN Alert's own toolbar has Reply/Reply All buttons
// marked Visibility="Collapsed" (SSinAlertFormWpf.xaml) — only meant to show
// up in a context the crawler never establishes — and Reply creates a *new*
// SIN Alert. findCandidates had no visibility/enabled check at all, so the
// crawler clicked them anyway: exactly the self-recursive "New SIN Alert
// opens New SIN Alert" chain, and it happened *before* this screen's own
// tabs (processed after all leaves) ever got a turn, burning the whole leaf
// pass on buttons no real user could ever see or reach. A disabled-but-
// visible control is the same story (a real user can see a grayed-out
// button, still can't click it) so both are covered here.
func TestCrawl_SkipsHiddenAndDisabledCandidates(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			hiddenNode("btnReply", "Button", strPtr("Reply")),
			disabledNode("btnSaveDisabled", "Button", strPtr("Save")),
			node("Tabs", "System.Windows.Controls.TabControl", nil),
			hiddenNode("HiddenTabs", "System.Windows.Controls.TabControl", nil),
			node("btnReal", "Button", strPtr("Open")),
		),
		"root/btnReal": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnReal"] = "root/btnReal"
	client.clickTransitions["root|btnReply"] = "root/repliedAgain" // must never be reached
	client.tabOptions["HiddenTabs"] = []string{"A", "B"}           // must never be reached

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, id := range []string{"btnReply", "btnSaveDisabled"} {
		if client.clickCalls[id] != 0 {
			t.Fatalf("%s was clicked %d times, want 0 (hidden/disabled — not reachable by a real user)", id, client.clickCalls[id])
		}
	}
	if _, called := client.setCalls["HiddenTabs=A"]; called {
		t.Fatalf("HiddenTabs was switched even though it's hidden")
	}
	if len(result.Root.Children) != 1 || result.Root.Children[0].ReachedVia != "btnReal" {
		t.Fatalf("Root.Children = %+v, want exactly one child reached via btnReal", result.Root.Children)
	}
}

func TestCrawl_OnProgressFiresPerScreenWithLiveCounts(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnA", "Button", strPtr("A")),
			node("btnB", "Button", strPtr("B")),
		),
		// btnB is a persistent nav-panel-style button (present regardless of
		// which screen is currently showing) — exploreLeaves (crawl.go)
		// verifies a candidate still exists in the latest known tree before
		// clicking it, so root/A needs to actually keep it around, matching
		// a real persistent nav panel, for btnB to still be reachable.
		"root/A": node("MainWindow", "Window", nil, node("btnB", "Button", strPtr("B"))),
		"root/B": node("MainWindow", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickTransitions["root|btnA"] = "root/A"
	client.clickTransitions["root|btnB"] = "root/B"
	// Nav-panel-style buttons stay clickable regardless of which screen is
	// currently showing (like a real persistent nav panel), so btnB must
	// also be reachable after btnA fired and moved the fake's state along.
	client.clickTransitions["root/A|btnB"] = "root/B"

	var progressCounts []int
	opts := Options{OnProgress: func(partial *Result) {
		progressCounts = append(progressCounts, partial.ScreenCount)
	}}

	result, err := New(client, opts, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Once for the root screen, once per leaf click (2) — in that order,
	// each reflecting the count *as of that call*, not the final count.
	want := []int{1, 2, 3}
	if len(progressCounts) != len(want) {
		t.Fatalf("OnProgress fired %d times with counts %v, want %v", len(progressCounts), progressCounts, want)
	}
	for i, w := range want {
		if progressCounts[i] != w {
			t.Fatalf("progressCounts[%d] = %d, want %d (want %v, got %v)", i, progressCounts[i], w, want, progressCounts)
		}
	}
	if result.ScreenCount != 3 {
		t.Fatalf("final ScreenCount = %d, want 3", result.ScreenCount)
	}
}

func TestCrawl_HitScreenCapReportedAccurately(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil, node("Tabs", "TabControl", nil)),
	}
	var options []string
	client := newFakeClient("root", nodes)
	for i := 0; i < 10; i++ {
		opt := fmt.Sprintf("Opt%d", i)
		options = append(options, opt)
		state := "root/" + opt
		nodes[state] = node("MainWindow", "Window", nil)
		client.setTransitions["Tabs="+opt] = state
	}
	client.tabOptions["Tabs"] = options

	capped, err := New(client, Options{MaxScreens: 5}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !capped.HitScreenCap {
		t.Fatalf("HitScreenCap = false, want true (5 screens found against a 10-option tab)")
	}

	client2 := newFakeClient("root", nodes)
	client2.tabOptions["Tabs"] = options
	for _, opt := range options {
		client2.setTransitions["Tabs="+opt] = "root/" + opt
	}
	uncapped, err := New(client2, Options{MaxScreens: 200}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if uncapped.HitScreenCap {
		t.Fatalf("HitScreenCap = true, want false (11 screens found against a 200 cap)")
	}
}

func TestCrawl_RespectsMaxScreens(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil, node("Tabs", "TabControl", nil)),
	}
	var options []string
	client := newFakeClient("root", nodes)
	for i := 0; i < 10; i++ {
		opt := fmt.Sprintf("Opt%d", i)
		options = append(options, opt)
		state := "root/" + opt
		nodes[state] = node("MainWindow", "Window", nil)
		client.setTransitions["Tabs="+opt] = state
	}
	client.tabOptions["Tabs"] = options

	result, err := New(client, Options{MaxScreens: 5}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if result.ScreenCount != 5 {
		t.Fatalf("ScreenCount = %d, want 5 (capped)", result.ScreenCount)
	}
	if len(result.Root.Children) != 4 {
		t.Fatalf("len(Root.Children) = %d, want 4", len(result.Root.Children))
	}
}

func TestLooksLikeDialogOpener(t *testing.T) {
	cases := map[string]bool{
		"User Manager...":      true,
		"General Settings…":    true,
		"  Daily Log Types...": true, // leading/trailing whitespace tolerated
		"Change Password":      false,
		"Back":                 false,
		"":                     false,
	}
	for label, want := range cases {
		if got := looksLikeDialogOpener(label); got != want {
			t.Errorf("looksLikeDialogOpener(%q) = %v, want %v", label, got, want)
		}
	}
}

// TestCrawl_LeafClickThatOpensWindowIsExploredAndClosed reproduces the real
// scenario that motivated window exploration: clicking "New Daily Log"
// doesn't change the main shell's own state at all (it's a modeless form),
// so the pipe's default root would show nothing new happened — but a whole
// separate window opened, with its own controls, and it needs to be found
// like any other screen and then closed so it doesn't accumulate (see the
// WinForms Application.Run()-with-no-main-form incident this defends
// against: leaving these open is what previously took down the whole app).
func TestCrawl_WindowThatClosesItselfDoesNotInheritMainShellTabs(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("OpenDialog", "Button", strPtr("Open")),
			node("ShellTabs", "System.Windows.Controls.TabControl", strPtr("Home")),
		),
		"dialog": node("Dialog", "Window", nil,
			node("CloseDialog", "Button", strPtr("Close")),
		),
		"root/Home": node("MainWindow", "Window", nil,
			node("OpenDialog", "Button", strPtr("Open")),
			node("ShellTabs", "System.Windows.Controls.TabControl", strPtr("Home")),
		),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|OpenDialog"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "dlg", Title: "Dialog", TypeName: "Dialog", Framework: "Wpf"},
		State:  "dialog",
	}
	client.clickOpensWindow["root/Home|OpenDialog"] = client.clickOpensWindow["root|OpenDialog"]
	client.clickClosesWindow["dialog|CloseDialog"] = true
	client.tabOptions["ShellTabs"] = []string{"Home"}
	client.setTransitions["ShellTabs=Home"] = "root/Home"

	result, err := New(client, Options{MaxDepth: 4}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	open := childReachedVia(result.Root, "OpenDialog")
	if open == nil {
		t.Fatal("missing OpenDialog state")
	}
	dialog := childReachedVia(open, "window:Dialog")
	if dialog == nil {
		t.Fatal("missing Dialog window")
	}
	if childReachedVia(dialog, "ShellTabs=Home") != nil {
		t.Fatalf("closed dialog children = %v; main-shell tab leaked into dialog subtree", reachedViaList(dialog))
	}
	if childReachedVia(result.Root, "ShellTabs=Home") == nil {
		t.Fatalf("root children = %v, want ShellTabs=Home on main shell", reachedViaList(result.Root))
	}
}

func TestCrawl_LeafClickThatOpensWindowIsExploredAndClosed(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root":       node("MainWindow", "Window", nil, node("btnNewDailyLog", "Button", strPtr("New Daily Log"))),
		"dlg1/state": node("DailyLogForm", "Window", nil, node("txtNotes", "TextBox", nil)),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnNewDailyLog"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "dlg1", Title: "New Daily Log", TypeName: "DailyLogForm", Framework: "WinForms"},
		State:  "dlg1/state",
	}

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(result.Root.Children) != 1 {
		t.Fatalf("Root.Children = %+v, want exactly 1 (btnNewDailyLog)", result.Root.Children)
	}
	leafScreen := result.Root.Children[0]
	if leafScreen.ReachedVia != "btnNewDailyLog" {
		t.Fatalf("leafScreen.ReachedVia = %q, want btnNewDailyLog", leafScreen.ReachedVia)
	}
	if len(leafScreen.Children) != 1 {
		t.Fatalf("leafScreen.Children = %+v, want exactly 1 (the new window's own screen)", leafScreen.Children)
	}
	windowScreen := leafScreen.Children[0]
	if windowScreen.ReachedVia != "window:New Daily Log" {
		t.Fatalf("windowScreen.ReachedVia = %q, want %q", windowScreen.ReachedVia, "window:New Daily Log")
	}
	if windowScreen.Snapshot.ID != "DailyLogForm" {
		t.Fatalf("windowScreen.Snapshot.ID = %q, want DailyLogForm — the new window's own tree, not the main shell's", windowScreen.Snapshot.ID)
	}

	if client.closeCalls["dlg1"] != 1 {
		t.Fatalf("CloseWindow(dlg1) called %d times, want exactly 1", client.closeCalls["dlg1"])
	}
	if _, stillOpen := client.openWindows["dlg1"]; stillOpen {
		t.Fatalf("dlg1 is still open after explore — it must be closed before moving to the next candidate")
	}
	if client.focusedWindow != "" {
		t.Fatalf("focusedWindow = %q, want \"\" (main) after exploring and closing dlg1", client.focusedWindow)
	}
}

// TestCrawl_DenylistStillAppliesInsideOpenedWindow proves the new window gets
// exactly the same denylist/leaf rules as any other screen — exploring it is
// not a way to bypass the safety heuristics that gate the main shell.
func TestCrawl_DenylistStillAppliesInsideOpenedWindow(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil, node("btnOpenDlg", "Button", strPtr("Open"))),
		"dlg/state": node("SomeForm", "Window", nil,
			node("btnDelete", "Button", strPtr("Delete Record")),
			node("btnSafe", "Button", strPtr("Refresh")),
		),
		"dlg/afterSafe": node("SomeForm", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnOpenDlg"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "dlg", Title: "Some Form", TypeName: "SomeForm", Framework: "WinForms"},
		State:  "dlg/state",
	}
	client.clickTransitions["dlg/state|btnSafe"] = "dlg/afterSafe"
	client.clickTransitions["dlg/state|btnDelete"] = "dlg/deleted" // must never be reached

	if _, err := New(client, Options{}, nil).Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["btnDelete"] != 0 {
		t.Fatalf("btnDelete (inside the opened window) was clicked %d times, want 0 (denylisted)", client.clickCalls["btnDelete"])
	}
	if client.clickCalls["btnSafe"] != 1 {
		t.Fatalf("btnSafe (inside the opened window) was clicked %d times, want 1", client.clickCalls["btnSafe"])
	}
}

// TestCrawl_DedupScopedPerWindowNotGlobal proves an id that happens to be
// reused between the main shell and an opened window (very plausible: both
// are frequently just positional ids like "Button[0]") is treated as two
// independent candidates, not deduped against each other.
// TestCrawl_DedupScopedPerWindowNotGlobal also doubles as the regression test
// for pruneAgainstStart's window scoping: PruneUnchangedFromRoot (prune.go)
// would otherwise see "Shared" inside dlg as byte-identical to "Shared" on
// root and drop it from dlg's own snapshot entirely — never clicked at all
// from there, indistinguishable from real duplicate chrome. Confirmed live:
// this exact scenario broke this exact test the first time
// pruneAgainstStart was applied unconditionally to every screen.
func TestCrawl_DedupScopedPerWindowNotGlobal(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root":       node("MainWindow", "Window", nil, node("btnOpenDlg", "Button", strPtr("Open")), node("Shared", "Button", strPtr("Refresh"))),
		"root/after": node("MainWindow", "Window", nil, node("btnOpenDlg", "Button", strPtr("Open"))),
		"dlg/state":  node("SomeForm", "Window", nil, node("Shared", "Button", strPtr("Refresh"))),
		"dlg/after":  node("SomeForm", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnOpenDlg"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "dlg", Title: "Some Form", TypeName: "SomeForm", Framework: "WinForms"},
		State:  "dlg/state",
	}
	client.clickTransitions["root|Shared"] = "root/after"
	client.clickTransitions["dlg/state|Shared"] = "dlg/after"

	if _, err := New(client, Options{}, nil).Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.clickCalls["Shared"] != 2 {
		t.Fatalf("Shared was clicked %d times, want 2 (once on the main shell, once inside the opened window — same id, different windows)", client.clickCalls["Shared"])
	}
}

// TestCrawl_WindowThatReopensItsOwnTypeIsNotExploredFurther reproduces a real
// incident crawling VisualCasino: "New SIN Alert"'s own detail form has a
// toolbar button that opens *another* "New SIN Alert" — a genuinely distinct
// window instance every time, so no id-based dedup or label-based denylist
// would ever catch it. Left unguarded this chained 5-6+ levels deep in one
// run (bounded only by MaxDepth), each level's window unable to close until
// everything beneath it finished exploring — visually, a growing stack of
// "New SIN Alert" windows never fully closing. This proves the second
// instance is still captured as a screen (its existence is real, useful
// information) but not explored further once its type is already an
// ancestor of itself.
func TestCrawl_WindowThatReopensItsOwnTypeIsNotExploredFurther(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil, node("btnOpenX", "Button", strPtr("New X"))),
		"winX1/state": node("SinAlertForm", "Window", nil,
			node("btnOpenXAgain", "Button", strPtr("New X")),
		),
		"winX2/state": node("SinAlertForm", "Window", nil,
			node("btnOpenXAgain", "Button", strPtr("New X")), // must never actually be clicked
		),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnOpenX"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "winX1", Title: "New X", TypeName: "SinAlertForm", Framework: "Wpf"},
		State:  "winX1/state",
	}
	client.clickOpensWindow["winX1/state|btnOpenXAgain"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "winX2", Title: "New X", TypeName: "SinAlertForm", Framework: "Wpf"},
		State:  "winX2/state",
	}

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	var windowScreens []*Screen
	var walk func(s *Screen)
	walk = func(s *Screen) {
		if strings.HasPrefix(s.ReachedVia, "window:") {
			windowScreens = append(windowScreens, s)
		}
		for _, c := range s.Children {
			walk(c)
		}
	}
	walk(result.Root)

	if len(windowScreens) != 2 {
		t.Fatalf("found %d window: screens, want exactly 2 (winX1 and winX2, both captured) — got %+v", len(windowScreens), windowScreens)
	}

	var winX2Screen *Screen
	for _, s := range windowScreens {
		if len(s.Children) == 0 {
			winX2Screen = s
		}
	}
	if winX2Screen == nil {
		t.Fatalf("neither window screen has zero children — winX2 (the second SinAlertForm) must not have been explored further")
	}

	if client.clickCalls["btnOpenXAgain"] != 1 {
		t.Fatalf("btnOpenXAgain was clicked %d times, want exactly 1 — clicking it again from inside winX2 would mean the cycle guard failed to stop recursion", client.clickCalls["btnOpenXAgain"])
	}

	foundCycleSkip := false
	for _, sk := range result.Skipped {
		if sk.ID == "winX2" {
			foundCycleSkip = true
		}
	}
	if !foundCycleSkip {
		t.Fatalf("Skipped = %+v, want an entry recorded for winX2 explaining it wasn't explored further", result.Skipped)
	}
}

// TestCrawl_NativeWindowIsCapturedButNeverFocusedOrExplored reproduces a real
// incident crawling VisualCasino: a click opened a MessageBox — a real,
// visible, closeable top-level window that is neither a WPF Window nor a
// WinForms Form (dotnet/UiHooks' AllOpenWindows reports these with
// Framework "Native", since there's no managed control tree to walk).
// Focusing or snapshotting one would just fail server-side; this proves the
// crawler doesn't even try — it records the window's existence (useful: an
// action opened *something*) and lets it be closed without ever calling
// FocusWindow/Snapshot on it.
func TestCrawl_NativeWindowIsCapturedButNeverFocusedOrExplored(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil, node("btnAlert", "Button", strPtr("Alert"))),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnAlert"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "msgbox1", Title: "Confirm", TypeName: "(native dialog)", Framework: "Native"},
		State:  "", // never read — exploreOneWindow must not snapshot a Native window at all
	}

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.focusCalls["msgbox1"] != 0 {
		t.Fatalf("FocusWindow(msgbox1) called %d times, want 0 — a Native-framework window has no control tree to focus into", client.focusCalls["msgbox1"])
	}
	if client.closeCalls["msgbox1"] != 1 {
		t.Fatalf("CloseWindow(msgbox1) called %d times, want exactly 1", client.closeCalls["msgbox1"])
	}

	var windowScreen *Screen
	var walk func(s *Screen)
	walk = func(s *Screen) {
		if s.ReachedVia == "window:Confirm" {
			windowScreen = s
		}
		for _, c := range s.Children {
			walk(c)
		}
	}
	walk(result.Root)
	if windowScreen == nil {
		t.Fatalf("no screen reached via \"window:Confirm\" — the MessageBox's existence must still be recorded")
	}
	if len(windowScreen.Children) != 0 {
		t.Fatalf("windowScreen.Children = %+v, want none — nothing to explore inside a native dialog", windowScreen.Children)
	}
}

// TestCrawl_NestedWindowInsideWindowRestoresFocusNotMainRoot reproduces a real
// bug found crawling VisualCasino: a leaf *inside* an already-opened window
// ("New Person") itself opened a second window ("Contact Us / Feedback").
// exploreNewWindows unconditionally reset focus to the main root when it
// finished, instead of back to "New Person" — so every candidate on "New
// Person" processed *after* that point resolved against the wrong live tree
// ("no element with id" for all of them), and a stray id collision against
// the main shell's own menu re-triggered "New Person" a second time. This
// proves focus is restored to the *enclosing* window, not main, so a later
// sibling candidate on that same window still resolves correctly.
func TestCrawl_NestedWindowInsideWindowRestoresFocusNotMainRoot(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil, node("btnOpenA", "Button", strPtr("Open A"))),
		"winA/state1": node("WinA", "Window", nil,
			node("btnOpenB", "Button", strPtr("Open B")),    // processed first (tree order) — opens a nested window
			node("btnSafeInWinA", "Button", strPtr("Safe")), // must still be reachable afterward
		),
		"winA/afterSafe": node("WinA", "Window", nil),
		"winB/state1":    node("WinB", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.clickOpensWindow["root|btnOpenA"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "winA", Title: "Win A", TypeName: "WinA", Framework: "WinForms"},
		State:  "winA/state1",
	}
	client.clickOpensWindow["winA/state1|btnOpenB"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "winB", Title: "Win B", TypeName: "WinB", Framework: "WinForms"},
		State:  "winB/state1",
	}
	client.clickTransitions["winA/state1|btnSafeInWinA"] = "winA/afterSafe"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// clickCalls only proves Click() was invoked, not that it landed
	// correctly — a call resolved against the wrong (main) tree still
	// increments it while silently failing (ok:false). What actually proves
	// the fix: a screen reached via "btnSafeInWinA" exists in the result,
	// which only happens if that click's state transition really took
	// effect against winA's own tree.
	var found bool
	var walk func(s *Screen)
	walk = func(s *Screen) {
		if s.ReachedVia == "btnSafeInWinA" {
			found = true
		}
		for _, c := range s.Children {
			walk(c)
		}
	}
	walk(result.Root)
	if !found {
		t.Fatalf("no screen reached via btnSafeInWinA — if focus was wrongly left on main after closing winB, this click would have resolved against the wrong tree and silently failed instead of transitioning winA's own state")
	}

	if client.focusedWindow != "" {
		t.Fatalf("focusedWindow = %q at end of crawl, want \"\" (main) — winA itself should have been closed and focus reset all the way out", client.focusedWindow)
	}
}

// TestCrawl_ClosesLeftoverWindowsEvenWhenAlreadyExplored proves a window still
// listed as open on a later check gets another close attempt even though it
// was already explored (and must not be re-explored a second time) — leaving
// more than one extra window open is exactly the accumulation pattern that
// previously took down the whole app, so closing must not depend on "did we
// already explore this", only on "is it still open".
func TestCrawl_ClosesLeftoverWindowsEvenWhenAlreadyExplored(t *testing.T) {
	nodes := map[string]uihooks.Node{
		"root": node("MainWindow", "Window", nil,
			node("btnOpenDlg", "Button", strPtr("Open")),
			node("btnOther", "Button", strPtr("Other")),
		),
		"root/other": node("MainWindow", "Window", nil),
		"dlg/state":  node("SomeForm", "Window", nil),
	}
	client := newFakeClient("root", nodes)
	client.closeNoOp["dlg"] = true // simulates a FormClosing handler that cancels — Close() "succeeds" but the window stays open
	client.clickOpensWindow["root|btnOpenDlg"] = fakeWindowOpen{
		Window: uihooks.WindowInfo{ID: "dlg", Title: "Some Form", TypeName: "SomeForm", Framework: "WinForms"},
		State:  "dlg/state",
	}
	client.clickTransitions["root|btnOther"] = "root/other"

	result, err := New(client, Options{}, nil).Run()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if client.closeCalls["dlg"] != 2 {
		t.Fatalf("CloseWindow(dlg) called %d times, want exactly 2 (once per leaf click's window check, since it never actually closed)", client.closeCalls["dlg"])
	}

	var windowScreens int
	var count func(s *Screen)
	count = func(s *Screen) {
		if strings.HasPrefix(s.ReachedVia, "window:") {
			windowScreens++
		}
		for _, c := range s.Children {
			count(c)
		}
	}
	count(result.Root)
	if windowScreens != 1 {
		t.Fatalf("found %d window: screens, want exactly 1 (dlg must not be re-explored just because it's still open on a later check)", windowScreens)
	}
}
