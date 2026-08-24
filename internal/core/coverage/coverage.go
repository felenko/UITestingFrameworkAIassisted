// Package coverage answers one question: of the controls a saved crawl tree
// (internal/core/crawl) discovered, which ones does a YAML session's steps
// and asserts actually touch? Static only — it compares text, it never runs
// anything — so it's cheap enough to run before writing a new test case, to
// find where the gaps genuinely are instead of guessing.
package coverage

import (
	"sort"
	"strings"

	"github.com/felenko/uitest/internal/core/crawl"
	"github.com/felenko/uitest/internal/core/locator"
	"github.com/felenko/uitest/internal/core/session"
	"github.com/felenko/uitest/internal/core/uihooks"
)

// Targets is the set of control identifiers a session's machine commands
// reference, split by confidence:
//
//   - Exact: uihook_*/assert_uihook's target.id, or a mouse action's
//     uia.automationId. Compares directly against a uihooks.Node's Id — a
//     UiHooks Id and a UIA automationId are normally both derived from the
//     same WinForms .Name/WPF x:Name, so this is usually a real match, not
//     a guess.
//   - ByName: a mouse action's uia.name, or a harvested find: locator's
//     name. Compares against a node's displayed Value or inferred label
//     instead, since UIA "name" is the accessible name text, not an id —
//     lower confidence, still a useful signal.
type Targets struct {
	Exact  map[string]bool
	ByName map[string]bool
}

// ExtractTargets walks every command a session can execute — session-level
// hooks, every test case's setup/steps/teardown/cleanup, every validation
// assert, and repeat: bodies — and collects what each one targets. store may
// be nil (a session with no harvested locators yet is normal, not an error);
// pass locator.Load(locator.PathFor(sessionPath)) for a real one.
func ExtractTargets(sess *session.Session, store *locator.Store) Targets {
	exact := map[string]bool{}
	byName := map[string]bool{}

	var walkCmds func(cmds []session.Command)
	collect := func(cmd *session.Command) {
		if cmd.Target != nil && cmd.Target.ID != "" {
			exact[cmd.Target.ID] = true
		}
		if cmd.UIA != nil {
			if cmd.UIA.AutomationID != "" {
				exact[cmd.UIA.AutomationID] = true
			}
			if cmd.UIA.Name != "" {
				byName[cmd.UIA.Name] = true
			}
		}
		if cmd.Find != "" && store != nil {
			if e := store.Get(cmd.Find); e != nil {
				if e.UIA.AutomationID != "" {
					exact[e.UIA.AutomationID] = true
				}
				if e.UIA.Name != "" {
					byName[e.UIA.Name] = true
				}
			}
		}
		if len(cmd.Steps) > 0 { // repeat: body commands
			walkCmds(cmd.Steps)
		}
	}
	walkCmds = func(cmds []session.Command) {
		for i := range cmds {
			collect(&cmds[i])
		}
	}
	walkSteps := func(steps []session.Step) {
		for _, st := range steps {
			walkCmds(st.Machine)
		}
	}

	walkSteps(sess.Session.Setup)
	walkSteps(sess.Session.BeforeEach)
	walkSteps(sess.Session.AfterEach)
	walkSteps(sess.Session.RecoverSteps)
	for _, tc := range sess.TestCases {
		walkSteps(tc.Setup)
		walkSteps(tc.Steps)
		walkSteps(tc.Teardown)
		walkSteps(tc.Cleanup)
		walkCmds(tc.Validation.Assert)
	}

	return Targets{Exact: exact, ByName: byName}
}

// interactiveHints classifies a control TypeName as something a test could
// plausibly target — the same clickable/selectable split used to size the
// app's interactive surface. Containers/panels/labels are deliberately
// excluded from Report's totals: they're never referenced by id/automationId
// in a real step, so counting them only dilutes the percentage without ever
// being coverable.
var interactiveHints = []string{
	"button", "menuitem", "toolstripbutton", "toolstripmenuitem",
	"hyperlink", "linklabel",
	"tabitem", "tabpage", "combobox", "checkbox", "radiobutton",
	"listview", "datagridview", "listbox",
}

func isInteractive(typeName string) bool {
	l := strings.ToLower(typeName)
	for _, h := range interactiveHints {
		if strings.Contains(l, h) {
			return true
		}
	}
	return false
}

// ControlInfo is one interactive control found in the crawl tree, with
// whether Targets covers it.
type ControlInfo struct {
	ID       string
	Path     string
	TypeName string
	Label    string // node.Value, falling back to the crawler's inferred nearby label
	Covered  bool
}

// ScreenCoverage is one crawled screen's interactive controls and how many
// of them Targets covers. A control can appear under more than one
// ScreenCoverage — the same persistent widget rediscovered on several
// screens counts on each one, since "which screens still need a test" is
// the point, not a deduplicated inventory (see crawler-chrome-deduplication
// for why the crawl tree itself doesn't collapse these either).
type ScreenCoverage struct {
	Breadcrumb string
	Total      int
	Covered    int
	Controls   []ControlInfo
}

// Report is the full match of Targets against a crawl.Result.
type Report struct {
	TotalControls   int
	CoveredControls int
	Screens         []ScreenCoverage
}

// Match walks every screen in result and checks each interactive control
// against targets.
func Match(targets Targets, result *crawl.Result) Report {
	var rep Report
	if result == nil || result.Root == nil {
		return rep
	}

	var walkScreens func(s *crawl.Screen, path string)
	walkScreens = func(s *crawl.Screen, path string) {
		p := path + " > " + s.ReachedVia
		sc := ScreenCoverage{Breadcrumb: p}

		var walkNodes func(n uihooks.Node)
		walkNodes = func(n uihooks.Node) {
			if n.ID != "" && isInteractive(n.TypeName) {
				label := ""
				if n.Value != nil {
					label = *n.Value
				}
				if n.Label != nil && *n.Label != "" {
					label = *n.Label
				}
				covered := targets.Exact[n.ID] || (label != "" && targets.ByName[label])
				sc.Controls = append(sc.Controls, ControlInfo{
					ID: n.ID, Path: n.Path, TypeName: n.TypeName, Label: label, Covered: covered,
				})
				sc.Total++
				if covered {
					sc.Covered++
				}
			}
			for _, c := range n.Children {
				walkNodes(c)
			}
		}
		walkNodes(s.Snapshot)

		rep.Screens = append(rep.Screens, sc)
		rep.TotalControls += sc.Total
		rep.CoveredControls += sc.Covered

		for _, c := range s.Children {
			walkScreens(c, p)
		}
	}
	walkScreens(result.Root, "")

	sort.SliceStable(rep.Screens, func(i, j int) bool { return rep.Screens[i].Breadcrumb < rep.Screens[j].Breadcrumb })
	return rep
}
