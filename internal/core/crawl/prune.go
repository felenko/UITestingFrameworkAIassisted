package crawl

import (
	"reflect"
	"regexp"
	"strings"

	"github.com/felenko/uitest/internal/core/uihooks"
)

// positionalID matches the walker's positional-fallback id shape,
// "{parentId}/{TypeName}[{index}]" (dotnet/UiHooks README, "Element ids") —
// i.e. a node nobody bothered to name, generated purely to keep every node
// addressable. A node whose id doesn't end this way was either explicitly
// named (AutomationId/Name) or is the walk root, both meaningful.
var positionalID = regexp.MustCompile(`\[\d+\]$`)

// interestingTypeSuffixes are control types worth keeping even when
// positionally-id'd: they carry testable state (value, selection, rows) or
// are the same set the crawl engine itself treats as tab/leaf candidates.
// Matched against the *suffix* of the short type name, not a substring
// anywhere in it — matching anywhere would also catch control-template
// internals that merely start with a keyword but aren't one, e.g. a
// TextBox's own internal "TextBoxView"/"TextBoxLineDrawingVisual" rendering
// primitives are not TextBoxes and should stay pruned; "SinAlertListView"
// (a real app subclass of ListView) still matches correctly since it *ends*
// with the base type name, which is the actual C#/WPF naming convention.
var interestingTypeSuffixes = [...]string{
	"Button", "MenuItem", "Hyperlink",
	"TextBox", "CheckBox", "RadioButton", "ComboBox", "ListBox",
	"PasswordBox", "DateTimePicker", "ListView", "DataGrid", "DataGridView", "TabControl",
	// Label is kept even unnamed/positional specifically so AttachNearbyLabels
	// (below) has something to find — WinForms form-field captions are a
	// separate Label control next to its target, not a formal association,
	// and most are Designer-named anyway (surviving pruning regardless), but
	// this covers the rest too.
	"Label",
}

// frameworkNamespacePrefixes are WPF/WinForms's own types — control
// templates, chrome, layout primitives — as opposed to an app's own
// components. "System.Windows.Forms." nodes already match the
// "System.Windows." prefix, so it doesn't need its own entry.
var frameworkNamespacePrefixes = [...]string{
	"System.Windows.",           // WPF: Controls, Controls.Primitives, Documents, Shapes, Media, ...
	"Microsoft.Windows.Themes.", // WPF built-in theme chrome, e.g. ListBoxChrome, ButtonChrome
}

func isFrameworkType(typeName string) bool {
	for _, prefix := range frameworkNamespacePrefixes {
		if strings.HasPrefix(typeName, prefix) {
			return true
		}
	}
	return false
}

func isInterestingNode(n uihooks.Node) bool {
	if n.Role != "" {
		switch n.Role {
		case "Window", "Group", "Button", "Menu", "MenuItem", "Toolbar",
			"Tab", "TabItem", "CheckBox", "RadioButton", "ComboBox", "ListBox",
			"ListView", "DataGrid", "TreeView", "TextBox", "PasswordBox",
			"DatePicker", "NumericUpDown", "Slider", "ProgressBar", "Label":
			return true
		default:
			return false
		}
	}

	if !positionalID.MatchString(n.ID) {
		return true // explicitly named — always interesting regardless of type
	}

	short := shortTypeName(n.TypeName)
	if short == "ToggleButton" || short == "RepeatButton" {
		// A bare, unnamed ToggleButton/RepeatButton is almost always a
		// control-template internal part (a ComboBox's drop-down arrow, or a
		// ScrollBar/Slider's increment/decrement arrow), not a real control —
		// real toggle-style controls are their own, differently named types
		// (CheckBox, RadioButton) and still match below.
		return false
	}
	for _, suffix := range interestingTypeSuffixes {
		if strings.HasSuffix(short, suffix) {
			return true
		}
	}

	// A type outside WPF/WinForms's own namespaces is the app's own
	// component — a business-domain UserControl (e.g. "SinAlertSearchCriteriaWpf")
	// — not generic chrome, even when nobody bothered to name the instance.
	// These are exactly the nodes that give the pruned tree meaningful
	// grouping/labels; without this, a whole custom panel and everything in
	// it collapses into whatever generic ancestor (or the window itself)
	// happens to survive pruning, and the panel's identity is lost.
	return !isFrameworkType(n.TypeName)
}

func shortTypeName(typeName string) string {
	if i := strings.LastIndex(typeName, "."); i >= 0 {
		return typeName[i+1:]
	}
	return typeName
}

// PruneTree drops pure layout/chrome nodes (Border, Grid, AdornerDecorator,
// ContentPresenter, ScrollViewer, ...) from a snapshot tree — the levels a
// real WPF/WinForms visual tree accumulates from control templates and
// window chrome, which a human reviewing the crawl's output has no interest
// in. Only nodes that were explicitly named, or whose control type is
// obviously interactive/value-bearing, are kept; everything else is elided
// transparently, so a meaningful node many chrome-levels deep still ends up
// directly under its nearest meaningful ancestor instead of being lost or
// left buried. The root itself is always kept regardless (it's the anchor
// every screen hangs off, even on the rare tree whose root id happens to
// look positional).
func PruneTree(root uihooks.Node) uihooks.Node {
	root.Children = pruneChildren(root.Children)
	return root
}

func pruneChildren(children []uihooks.Node) []uihooks.Node {
	if len(children) == 0 {
		return nil
	}
	pruned := make([]uihooks.Node, 0, len(children))
	for _, child := range children {
		pruned = append(pruned, pruneNode(child)...)
	}
	return pruned
}

// pruneNode returns the node(s) that should appear in place of n in its
// parent's pruned children: itself (with its own children pruned) when
// interesting, or its already-pruned children spliced in directly when n
// itself is just chrome.
func pruneNode(n uihooks.Node) []uihooks.Node {
	// A hidden tab page/control is not part of the screen the user is looking
	// at. Dropping the whole subtree is essential: splicing its children in
	// combined every inactive WinForms TabPage into one fictional screen and
	// produced dozens of duplicate Designer ids. Closed menu definitions are
	// the exception—their items become visible when the user opens the menu.
	if !n.IsVisible && n.Role != "Menu" && n.Role != "MenuItem" && n.Role != "Toolbar" {
		return nil
	}

	prunedKids := pruneChildren(n.Children)
	if n.TemplatePart {
		return prunedKids
	}
	if isInterestingNode(n) {
		n.Children = prunedKids
		return []uihooks.Node{n}
	}
	return prunedKids
}

// labeledTypeSuffixes are input-like control types worth labeling when they
// have no value of their own to show.
var labeledTypeSuffixes = [...]string{"Button", "ComboBox", "TextBox", "CheckBox", "ListBox"}

// toggleTypeSuffixes are checkbox/radio-style controls that always benefit
// from a nearby label, regardless of their own value — unlike a Button
// (whose Content usually already says what it does, e.g. "Save") or an
// empty TextBox/ComboBox, a CheckBox's own Value is always just "True" or
// "False", which never says *what* it's toggling. Found live crawling
// VisualCasino: pages of "True CheckBox[12]"-style entries with no
// indication of what setting each one actually controls.
var toggleTypeSuffixes = [...]string{"CheckBox", "RadioButton"}

// AttachNearbyLabels is best-effort enrichment for value-less input controls
// (an empty search-criteria TextBox/ComboBox/CheckBox/ListBox, or an
// icon-only Button) — WinForms form-field labeling is almost always just a
// separate Label control positioned next to its target, not a formal
// accessible-name association, so there's no reliable link to follow. This
// takes the pragmatic middle ground: for each such control, look at its
// immediate siblings *after pruning* (so chrome removed between a Label and
// its target doesn't defeat the match) for a Label, preferring the one
// immediately before it (the more common convention) and falling back to
// the one immediately after.
//
// This is necessarily approximate. A form that groups several Labels before
// several targets (Label, Label, ComboBox, ComboBox — seen in
// VisualCasino's dispatch search criteria) breaks pure adjacency, and a
// mismatch is possible; there's no more reliable signal to use without
// control bounds/position, which UiHooks doesn't currently capture.
func AttachNearbyLabels(root uihooks.Node) uihooks.Node {
	attachLabels(root.Children)
	return root
}

// StripLabels removes the temporary caption nodes retained while
// AttachNearbyLabels associates them with nearby inputs. Labels are useful
// metadata, but are not actionable controls in the call tree.
func StripLabels(root uihooks.Node) uihooks.Node {
	root.Children = stripLabelChildren(root.Children)
	return root
}

// StripLayoutObjectValues removes WPF's object-type fallback masquerading as
// visible text. A Window/UserControl whose Content is a Grid can otherwise
// report "System.Windows.Controls.Grid" as its Value even though no user sees
// that caption. The actual Grid node is already transparently spliced by
// PruneTree; clearing this pseudo-value keeps the meaningful form/container
// and lets its retained controls appear directly beneath it.
func StripLayoutObjectValues(root uihooks.Node) uihooks.Node {
	stripLayoutObjectValues(&root)
	return root
}

func stripLayoutObjectValues(node *uihooks.Node) {
	if node.Value != nil && strings.TrimSpace(*node.Value) == "System.Windows.Controls.Grid" {
		node.Value = nil
	}
	for i := range node.Children {
		stripLayoutObjectValues(&node.Children[i])
	}
}

func stripLabelChildren(children []uihooks.Node) []uihooks.Node {
	out := make([]uihooks.Node, 0, len(children))
	for _, child := range children {
		child.Children = stripLabelChildren(child.Children)
		if child.Role == "Label" || (child.Role == "" && isLabelType(child)) {
			out = append(out, child.Children...)
			continue
		}
		out = append(out, child)
	}
	return out
}

func PrepareTree(root uihooks.Node) uihooks.Node {
	return StripLayoutObjectValues(StripLabels(AttachNearbyLabels(PruneTree(root))))
}

func attachLabels(children []uihooks.Node) {
	for i := range children {
		if needsLabel(children[i]) {
			if lbl := adjacentLabelText(children, i); lbl != "" {
				children[i].Label = &lbl
			}
		}
		attachLabels(children[i].Children)
	}
}

func needsLabel(n uihooks.Node) bool {
	short := shortTypeName(n.TypeName)

	for _, suffix := range toggleTypeSuffixes {
		if strings.HasSuffix(short, suffix) {
			return true
		}
	}

	if hasValue(n) {
		return false
	}
	for _, suffix := range labeledTypeSuffixes {
		if strings.HasSuffix(short, suffix) {
			return true
		}
	}
	return false
}

func hasValue(n uihooks.Node) bool {
	return n.Value != nil && strings.TrimSpace(*n.Value) != ""
}

func isLabelType(n uihooks.Node) bool {
	return shortTypeName(n.TypeName) == "Label"
}

func adjacentLabelText(siblings []uihooks.Node, index int) string {
	if index > 0 && isLabelType(siblings[index-1]) && hasValue(siblings[index-1]) {
		return strings.TrimSpace(*siblings[index-1].Value)
	}
	if index+1 < len(siblings) && isLabelType(siblings[index+1]) && hasValue(siblings[index+1]) {
		return strings.TrimSpace(*siblings[index+1].Value)
	}
	return ""
}

// PruneUnchangedFromRoot drops any subtree of node that is structurally
// identical (deep-equal, id-matched) to the correspondingly-id'd subtree in
// baseline entirely, leaving only what actually differs.
//
// VisualCasino's MainShellWindow chrome (its MainMenuBar, an "update
// available" banner, ...) is identical on every screen reached via ordinary
// navigation — every leaf-click/tab-switch snapshot is a *full* walk from
// the current root (dotnet/UiHooks README), not "just what changed" — found
// live: "Create New Enrollment", "Administration", "Search", "Daily Logs",
// "Incident Reporting", ... (every nav-panel screen) each fully re-stored
// the exact same MainMenuBar subtree already visible once on the crawl's
// start screen, both bloating the saved JSON and making the tree view
// tedious to browse (the same chrome, expandable and identical, under every
// single screen). A matching subtree is dropped outright rather than left as
// a placeholder line — it was already fully visible once on the start
// screen, so even a one-line "(unchanged)" marker for every one of these on
// every screen is exactly the same noise this exists to remove.
//
// This costs no exploration coverage: dedup (Engine.visited) already ensures
// any control inside a subtree this drops was only ever going to be clicked
// once regardless of which screen found it first, and anything that
// actually differs (a control whose IsEnabled/Value/etc. genuinely varies
// between screens) fails the equality check and is preserved in full,
// recursing to still drop whatever nested part *did* stay the same.
//
// baseline must be the crawl's *original* start screen, never a
// previously-pruned one — comparing against an already-pruned baseline would
// fail to recognize genuinely-identical content simply because the
// baseline's own structure was already stripped down.
func PruneUnchangedFromRoot(node, baseline uihooks.Node) uihooks.Node {
	node.Children = pruneUnchangedChildren(node.Children, baseline.Children)
	return node
}

func pruneUnchangedChildren(children, baselineChildren []uihooks.Node) []uihooks.Node {
	if len(children) == 0 {
		return children
	}

	baselineByID := make(map[string]uihooks.Node, len(baselineChildren))
	for _, b := range baselineChildren {
		baselineByID[b.ID] = b
	}

	out := make([]uihooks.Node, 0, len(children))
	for _, c := range children {
		b, ok := baselineByID[c.ID]
		switch {
		case ok && reflect.DeepEqual(c, b):
			// Dropped entirely — already fully visible once on the start screen.
		case ok:
			c.Children = pruneUnchangedChildren(c.Children, b.Children)
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}
