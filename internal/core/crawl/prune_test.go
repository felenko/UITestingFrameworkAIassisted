package crawl

import (
	"testing"

	"github.com/felenko/uitest/internal/core/uihooks"
)

func TestPruneTree_DropsChromeKeepsNamedAndInterestingNodes(t *testing.T) {
	// Mirrors the exact noise pattern seen crawling the real app:
	// MainShellWindow/Border[0]/AdornerDecorator[0]/ContentPresenter[0]/Grid[0]/Border[1]/...
	tree := node("MainShellWindow", "System.Windows.Window", nil,
		node("MainShellWindow/Border[0]", "System.Windows.Controls.Border", nil,
			node("MainShellWindow/Border[0]/AdornerDecorator[0]", "System.Windows.Documents.AdornerDecorator", nil,
				node("MainShellWindow/Border[0]/AdornerDecorator[0]/ContentPresenter[0]", "System.Windows.Controls.ContentPresenter", nil,
					node("MainShellWindow/Border[0]/AdornerDecorator[0]/ContentPresenter[0]/Grid[0]", "System.Windows.Controls.Grid", nil,
						node("SinAlerts", "System.Windows.Controls.TabControl", nil,
							node("SinAlerts/Border[1]", "System.Windows.Controls.Border", nil,
								node("SinAlertListView", "System.Windows.Forms.ListView", nil),
							),
						),
						node("Print", "System.Windows.Controls.Button", strPtr("Print")),
					),
				),
			),
		),
	)

	pruned := PruneTree(tree)

	if pruned.ID != "MainShellWindow" {
		t.Fatalf("root id = %q, want MainShellWindow", pruned.ID)
	}
	if len(pruned.Children) != 2 {
		t.Fatalf("root has %d children after pruning, want 2 (SinAlerts, Print) — got %+v", len(pruned.Children), childIDs(pruned))
	}

	var sinAlerts, print *uihooks.Node
	for i := range pruned.Children {
		switch pruned.Children[i].ID {
		case "SinAlerts":
			sinAlerts = &pruned.Children[i]
		case "Print":
			print = &pruned.Children[i]
		}
	}
	if sinAlerts == nil {
		t.Fatalf("SinAlerts not found directly under root after pruning — got %+v", childIDs(pruned))
	}
	if print == nil {
		t.Fatalf("Print not found directly under root after pruning — got %+v", childIDs(pruned))
	}

	if len(sinAlerts.Children) != 1 || sinAlerts.Children[0].ID != "SinAlertListView" {
		t.Fatalf("SinAlerts.Children = %+v, want exactly [SinAlertListView] (the intervening Border must be elided)", sinAlerts.Children)
	}
}

func TestPruneTree_ExcludesTemplateInternalsThatMerelyStartWithAKeyword(t *testing.T) {
	// A real bug found crawling the demo app: TextBox's own control template
	// contains "TextBoxView"/"TextBoxLineDrawingVisual" — substring matching
	// on "TextBox" kept them as if they were real TextBox controls. Suffix
	// matching must exclude both while still keeping the real TextBox.
	tree := node("root", "Window", nil,
		node("WpfTextBox", "System.Windows.Controls.TextBox", strPtr("hello"),
			node("WpfTextBox/Border[0]/TextBoxView[0]", "System.Windows.Controls.Primitives.TextBoxView", nil,
				node("WpfTextBox/Border[0]/TextBoxView[0]/TextBoxLineDrawingVisual[0]", "System.Windows.Controls.Primitives.TextBoxLineDrawingVisual", nil),
			),
		),
	)

	pruned := PruneTree(tree)

	if len(pruned.Children) != 1 || pruned.Children[0].ID != "WpfTextBox" {
		t.Fatalf("root.Children = %+v, want exactly [WpfTextBox]", childIDs(pruned))
	}
	if len(pruned.Children[0].Children) != 0 {
		t.Fatalf("WpfTextBox.Children = %+v, want empty (TextBoxView/TextBoxLineDrawingVisual are template internals, not real controls)", pruned.Children[0].Children)
	}
}

func TestPruneTree_ExcludesUnnamedToggleButtonButKeepsRealCheckBox(t *testing.T) {
	tree := node("root", "Window", nil,
		// A ComboBox's internal drop-down arrow — bare, unnamed ToggleButton.
		node("WpfComboBox/Grid[0]/ToggleButton[1]", "System.Windows.Controls.Primitives.ToggleButton", nil),
		node("WpfCheckBox", "System.Windows.Controls.CheckBox", strPtr("True")),
	)

	pruned := PruneTree(tree)

	if len(pruned.Children) != 1 || pruned.Children[0].ID != "WpfCheckBox" {
		t.Fatalf("root.Children = %+v, want exactly [WpfCheckBox] (bare ToggleButton is template noise)", childIDs(pruned))
	}
}

func TestPruneTree_KeepsWinFormsDataGridView(t *testing.T) {
	// DataGridView (WinForms) doesn't end with "DataGrid" — it must be its
	// own explicit keyword, not rely on a "DataGrid" suffix match.
	tree := node("root", "Window", nil,
		node("Grid/DataGridView[0]", "System.Windows.Forms.DataGridView", nil),
	)

	pruned := PruneTree(tree)

	if len(pruned.Children) != 1 || pruned.Children[0].ID != "Grid/DataGridView[0]" {
		t.Fatalf("root.Children = %+v, want the DataGridView kept", childIDs(pruned))
	}
}

func TestPruneTree_KeepsUnnamedCustomAppComponentsButNotFrameworkChrome(t *testing.T) {
	// Real bug found crawling VisualCasino: a custom business panel
	// (SinAlertSearchCriteriaWpf, outside the System.Windows.* namespace)
	// was being treated as chrome and pruned away along with everything
	// inside it, losing the one grouping label that made the surrounding
	// checkboxes meaningful — even though it has no explicit AutomationId.
	tree := node("root", "Window", nil,
		node("root/Border[0]", "System.Windows.Controls.Border", nil, // framework chrome — must go
			node("root/Border[0]/SinAlertSearchCriteriaWpf[0]", "Biometrica.VisualCasino.SinAlertSearchCriteriaWpf", nil, // app's own component — must stay
				node("root/Border[0]/SinAlertSearchCriteriaWpf[0]/DockPanel[0]", "System.Windows.Controls.DockPanel", nil, // chrome — must go
					node("root/Border[0]/SinAlertSearchCriteriaWpf[0]/DockPanel[0]/CheckBox[0]", "System.Windows.Controls.CheckBox", strPtr("True")),
				),
			),
		),
	)

	pruned := PruneTree(tree)

	if len(pruned.Children) != 1 || pruned.Children[0].TypeName != "Biometrica.VisualCasino.SinAlertSearchCriteriaWpf" {
		t.Fatalf("root.Children = %+v, want exactly the custom SinAlertSearchCriteriaWpf panel", childIDs(pruned))
	}
	panel := pruned.Children[0]
	if len(panel.Children) != 1 || panel.Children[0].TypeName != "System.Windows.Controls.CheckBox" {
		t.Fatalf("panel.Children = %+v, want exactly the CheckBox (DockPanel chrome must be elided)", panel.Children)
	}
}

func TestPruneTree_RootAlwaysKeptEvenIfPositionalID(t *testing.T) {
	tree := node("Weird/Window[0]", "System.Windows.Window", nil,
		node("Weird/Window[0]/Border[0]", "System.Windows.Controls.Border", nil),
	)

	pruned := PruneTree(tree)

	if pruned.ID != "Weird/Window[0]" {
		t.Fatalf("root id = %q, want it kept regardless of looking positional", pruned.ID)
	}
	if len(pruned.Children) != 0 {
		t.Fatalf("root.Children = %+v, want empty (Border has no interesting descendants)", pruned.Children)
	}
}

func TestPrepareTree_UsesRoles_DropsHiddenTabsAndNamedLayout(t *testing.T) {
	tree := node("Main", "App.MainWindow", nil,
		node("namedPanel", "System.Windows.Forms.Panel", nil,
			node("VisibleButton", "App.FancyAction", strPtr("Run"))),
		hiddenNode("OldPage", "System.Windows.Forms.TabPage", strPtr("Old"),
			node("HiddenButton", "App.FancyAction", strPtr("Do not show"))),
	)
	tree.Role = "Window"
	tree.Children[0].Role = "Other"
	tree.Children[0].Children[0].Role = "Button"
	tree.Children[1].Role = "TabItem"
	tree.Children[1].Children[0].Role = "Button"

	prepared := PrepareTree(tree)

	if len(prepared.Children) != 1 || prepared.Children[0].ID != "VisibleButton" {
		t.Fatalf("prepared children = %+v, want only VisibleButton (named Panel spliced, hidden TabPage subtree dropped)", childIDs(prepared))
	}
}

func TestPrepareTree_StripsLabelsAfterUsingThemAsMetadata(t *testing.T) {
	tree := node("Main", "Window", nil,
		node("caption", "System.Windows.Forms.Label", strPtr("Employee")),
		node("employee", "System.Windows.Forms.ComboBox", nil),
	)
	tree.Children[0].Role = "Label"
	tree.Children[1].Role = "ComboBox"

	prepared := PrepareTree(tree)

	if len(prepared.Children) != 1 || prepared.Children[0].ID != "employee" {
		t.Fatalf("prepared children = %+v, want only employee", childIDs(prepared))
	}
	if prepared.Children[0].Label == nil || *prepared.Children[0].Label != "Employee" {
		t.Fatalf("employee label = %v, want Employee", prepared.Children[0].Label)
	}
}

func TestPrepareTree_StripsGridObjectValueButKeepsContainerAndChildren(t *testing.T) {
	gridType := "System.Windows.Controls.Grid"
	tree := node("MainShellWindow", "App.MainShellWindow", &gridType,
		node("Grid[0]", "System.Windows.Controls.Grid", nil,
			node("Create", "System.Windows.Controls.Button", strPtr("Create"))),
	)
	tree.Role = "Window"
	tree.Children[0].Role = "Other"
	tree.Children[0].Children[0].Role = "Button"

	prepared := PrepareTree(tree)

	if prepared.Value != nil {
		t.Fatalf("root.Value = %q, want nil for WPF Grid object pseudo-caption", *prepared.Value)
	}
	if len(prepared.Children) != 1 || prepared.Children[0].ID != "Create" {
		t.Fatalf("root.Children = %+v, want Grid spliced and Create directly beneath root", childIDs(prepared))
	}
}

func childIDs(n uihooks.Node) []string {
	ids := make([]string, len(n.Children))
	for i, c := range n.Children {
		ids[i] = c.ID
	}
	return ids
}

func TestAttachNearbyLabels_PrefersPrecedingLabelSibling(t *testing.T) {
	tree := node("root", "Window", nil,
		node("label6", "System.Windows.Forms.Label", strPtr("Shift")),
		node("shiftComboBox", "Biometrica.VisualCasino.ShiftComboBox", nil),
	)

	labeled := AttachNearbyLabels(tree)

	combo := labeled.Children[1]
	if combo.Label == nil || *combo.Label != "Shift" {
		t.Fatalf("shiftComboBox.Label = %v, want \"Shift\"", combo.Label)
	}
}

func TestAttachNearbyLabels_FallsBackToFollowingLabelSibling(t *testing.T) {
	// Real pattern found crawling VisualCasino: textBoxKeyword is followed
	// by its label, not preceded by it.
	tree := node("root", "Window", nil,
		node("textBoxKeyword", "System.Windows.Forms.TextBox", nil),
		node("label3", "System.Windows.Forms.Label", strPtr("Keyword")),
	)

	labeled := AttachNearbyLabels(tree)

	textBox := labeled.Children[0]
	if textBox.Label == nil || *textBox.Label != "Keyword" {
		t.Fatalf("textBoxKeyword.Label = %v, want \"Keyword\"", textBox.Label)
	}
}

func TestAttachNearbyLabels_LeavesControlsWithTheirOwnValueAlone(t *testing.T) {
	tree := node("root", "Window", nil,
		node("label1", "System.Windows.Forms.Label", strPtr("Operator")),
		node("userComboBox1", "Biometrica.VisualCasino.UserComboBox", strPtr("All")),
	)

	labeled := AttachNearbyLabels(tree)

	combo := labeled.Children[1]
	if combo.Label != nil {
		t.Fatalf("userComboBox1.Label = %v, want nil (already has its own value \"All\")", *combo.Label)
	}
}

// TestAttachNearbyLabels_CheckBoxGetsLabelDespiteHavingAValue reproduces a
// real complaint crawling VisualCasino: pages of "True CheckBox[N]" entries
// with no indication of what setting each one actually controls. Unlike a
// ComboBox/TextBox (where "already has a value" genuinely means "already
// identifiable"), a CheckBox's own Value is always just "True"/"False" —
// never descriptive on its own — so it must still get a nearby label even
// though hasValue(n) is true.
func TestAttachNearbyLabels_CheckBoxGetsLabelDespiteHavingAValue(t *testing.T) {
	tree := node("root", "Window", nil,
		node("label1", "System.Windows.Forms.Label", strPtr("Send Alerts")),
		node("chkSendAlerts", "System.Windows.Forms.CheckBox", strPtr("True")),
	)

	labeled := AttachNearbyLabels(tree)

	checkbox := labeled.Children[1]
	if checkbox.Label == nil || *checkbox.Label != "Send Alerts" {
		t.Fatalf("chkSendAlerts.Label = %v, want \"Send Alerts\" (a checkbox's True/False value never describes what it toggles)", checkbox.Label)
	}
	if checkbox.Value == nil || *checkbox.Value != "True" {
		t.Fatalf("chkSendAlerts.Value = %v, want \"True\" still preserved — Label is additive, not a replacement", checkbox.Value)
	}
}

func TestAttachNearbyLabels_NoAdjacentLabelLeavesLabelNil(t *testing.T) {
	tree := node("root", "Window", nil,
		node("orphanTextBox", "System.Windows.Forms.TextBox", nil),
	)

	labeled := AttachNearbyLabels(tree)

	if labeled.Children[0].Label != nil {
		t.Fatalf("orphanTextBox.Label = %v, want nil (no adjacent Label)", *labeled.Children[0].Label)
	}
}

// TestPruneUnchangedFromRoot_DropsIdenticalChromeButKeepsWhatDiffers
// reproduces a real complaint crawling VisualCasino: every navigation screen
// (Enrollment, Administration, Search, Daily Logs, Incident Reporting, ...)
// is a full walk from MainShellWindow, and its chrome (MainMenuBar, an
// "update available" banner) doesn't change based on which nav tab is
// showing — so it was fully re-stored, byte-identical, under every single
// screen. Proves the fix drops an exactly-matching subtree entirely (not
// even a placeholder line) while leaving a same-id-but-different subtree
// fully expanded, and leaves a genuinely new id (not present in baseline at
// all) untouched.
func TestPruneUnchangedFromRoot_DropsIdenticalChromeButKeepsWhatDiffers(t *testing.T) {
	baseline := node("MainShellWindow", "Window", nil,
		node("MainMenuBar", "MainMenuBar", nil,
			node("btnSave", "Button", strPtr("Save")),
		),
		node("StatusBar", "StatusBar", strPtr("Ready")),
	)
	current := node("MainShellWindow", "Window", nil,
		node("MainMenuBar", "MainMenuBar", nil,
			node("btnSave", "Button", strPtr("Save")),
		),
		node("StatusBar", "StatusBar", strPtr("Loading...")), // same id, different content
		node("EnrollmentPanel", "Grid", nil),                 // not in baseline at all
	)

	pruned := PruneUnchangedFromRoot(current, baseline)

	if len(pruned.Children) != 2 {
		t.Fatalf("pruned.Children = %+v, want 2 — MainMenuBar dropped entirely (exact match), StatusBar and EnrollmentPanel kept", childIDs(pruned))
	}
	for _, id := range []string{"MainMenuBar"} {
		for _, c := range pruned.Children {
			if c.ID == id {
				t.Fatalf("%s is still present, want it dropped entirely — its whole subtree exactly matched baseline", id)
			}
		}
	}

	byID := map[string]uihooks.Node{}
	for _, c := range pruned.Children {
		byID[c.ID] = c
	}
	statusBar, ok := byID["StatusBar"]
	if !ok || statusBar.Value == nil || *statusBar.Value != "Loading..." {
		t.Fatalf("StatusBar = %+v, want its real value \"Loading...\" preserved — it genuinely differs from baseline, must not be dropped", statusBar)
	}
	if _, ok := byID["EnrollmentPanel"]; !ok {
		t.Fatalf("EnrollmentPanel missing — it has no baseline counterpart, must be kept untouched")
	}
}

// TestPruneUnchangedFromRoot_RecursesIntoPartiallyMatchingSubtree proves that
// when a node has the same id in both trees but its own subtree isn't a
// wholesale match (an extra child here), pruning still recurses into it to
// collapse whatever nested part *did* stay identical — not an all-or-nothing
// decision at that level. (A Toolbar whose *entire* subtree matches exactly
// collapses wholesale at the Toolbar level itself — that's the "identical
// chrome" test above. This is specifically the case where the container
// can't collapse because something inside it is new, but its unrelated
// siblings still can.)
func TestPruneUnchangedFromRoot_RecursesIntoPartiallyMatchingSubtree(t *testing.T) {
	baseline := node("root", "Window", nil,
		node("Toolbar", "Grid", nil,
			node("btnSave", "Button", strPtr("Save")),
			node("btnPrint", "Button", strPtr("Print")),
		),
	)
	current := node("root", "Window", nil,
		node("Toolbar", "Grid", nil,
			node("btnSave", "Button", strPtr("Save")),   // unchanged
			node("btnPrint", "Button", strPtr("Print")), // unchanged
			node("btnNew", "Button", strPtr("New")),     // new — Toolbar's own subtree can't match baseline wholesale
		),
	)

	pruned := PruneUnchangedFromRoot(current, baseline)

	toolbar := pruned.Children[0]
	if len(toolbar.Children) != 1 {
		t.Fatalf("Toolbar.Children = %+v, want 1 — btnSave/btnPrint dropped entirely (exact match), btnNew kept", childIDs(toolbar))
	}
	byID := map[string]uihooks.Node{}
	for _, c := range toolbar.Children {
		byID[c.ID] = c
	}
	for _, id := range []string{"btnSave", "btnPrint"} {
		if _, ok := byID[id]; ok {
			t.Fatalf("%s is still present, want it dropped entirely — it exactly matched baseline", id)
		}
	}
	if c, ok := byID["btnNew"]; !ok || c.Value == nil || *c.Value != "New" {
		t.Fatalf("btnNew = %+v, want its real value \"New\" preserved — it has no baseline counterpart", c)
	}
}
