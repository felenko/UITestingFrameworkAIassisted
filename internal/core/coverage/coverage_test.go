package coverage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/felenko/uitest/internal/core/crawl"
	"github.com/felenko/uitest/internal/core/locator"
	"github.com/felenko/uitest/internal/core/session"
	"github.com/felenko/uitest/internal/core/uihooks"
)

const testSessionYAML = `
version: 1
session:
  name: "Coverage Test"
  application:
    path: "C:\\fake\\app.exe"
  uihooks:
    pipe: "Fake.UiHooks"
testCases:
  - id: TC-1
    name: "case one"
    steps:
      - human: "click a uihook target"
        machine:
          action: uihook_click
          target: { id: buttonAddImage }
      - human: "click a uia automationId target"
        machine:
          action: mouse_click
          target: { x: 1, y: 1 }
          uia: { automationId: cbServer }
      - human: "click a uia name-only target"
        machine:
          action: mouse_click
          target: { x: 1, y: 1 }
          uia: { name: "Log Off" }
      - human: "click a find: target with a harvested locator"
        machine:
          action: mouse_click
          find: "the Administration menu"
    validation:
      human: "ok"
      assert:
        - action: assert_uihook
          target: { id: useAllImagesButton }
          state: enabled
`

const testLocatorsYAML = `
version: 1
locators:
  - find: "the Administration menu"
    uia:
      name: Administration
    approved: true
`

func strPtr(s string) *string { return &s }

func loadFixtureTargets(t *testing.T) Targets {
	t.Helper()
	dir := t.TempDir()
	sessPath := filepath.Join(dir, "sess.yaml")
	if err := os.WriteFile(sessPath, []byte(testSessionYAML), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(locator.PathFor(sessPath), []byte(testLocatorsYAML), 0644); err != nil {
		t.Fatal(err)
	}
	sess, err := session.Load(sessPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := locator.Load(locator.PathFor(sessPath))
	if err != nil {
		t.Fatal(err)
	}
	return ExtractTargets(sess, store)
}

func TestExtractTargets(t *testing.T) {
	targets := loadFixtureTargets(t)

	for _, id := range []string{"buttonAddImage", "cbServer", "useAllImagesButton"} {
		if !targets.Exact[id] {
			t.Errorf("expected exact target %q", id)
		}
	}
	for _, n := range []string{"Log Off", "Administration"} {
		if !targets.ByName[n] {
			t.Errorf("expected byName target %q", n)
		}
	}
	if len(targets.Exact) != 3 {
		t.Errorf("exact = %v, want exactly 3 entries", targets.Exact)
	}
	if len(targets.ByName) != 2 {
		t.Errorf("byName = %v, want exactly 2 entries", targets.ByName)
	}
}

// buildFixtureCrawl mirrors the shape a real `uitest crawl` produces: a root
// screen with a mix of covered and uncovered interactive controls, plus a
// non-interactive container (should never appear in Report) and a covered
// control repeated on a child screen (persistent chrome, counted on both).
func buildFixtureCrawl() *crawl.Result {
	root := &crawl.Screen{
		ReachedVia: "start",
		Snapshot: uihooks.Node{
			ID:       "MainShellWindow",
			TypeName: "Window",
			Children: []uihooks.Node{
				{ID: "buttonAddImage", TypeName: "Button", Value: strPtr("Add Image")},
				{ID: "cbServer", TypeName: "ComboBox", Value: strPtr("Server")},
				{ID: "btnUncovered", TypeName: "Button", Value: strPtr("Never Tested")},
				{ID: "logOffMenuItem", TypeName: "MenuItem", Value: strPtr("Log Off")},
				{ID: "panel1", TypeName: "Panel", Value: strPtr("not interactive, must be excluded")},
			},
		},
	}
	child := &crawl.Screen{
		ReachedVia: "buttonAddImage",
		Snapshot: uihooks.Node{
			ID:       "ImageAcquisitionForm",
			TypeName: "Window",
			Children: []uihooks.Node{
				{ID: "buttonAddImage", TypeName: "Button", Value: strPtr("Add Image")}, // same id, rediscovered
				{ID: "useAllImagesButton", TypeName: "Button", Value: strPtr("Use All")},
			},
		},
	}
	root.Children = []*crawl.Screen{child}
	return &crawl.Result{Root: root}
}

func TestMatch(t *testing.T) {
	targets := loadFixtureTargets(t)
	result := buildFixtureCrawl()

	report := Match(targets, result)

	// 4 interactive controls on root + 2 on child = 6 total (panel1 excluded).
	if report.TotalControls != 6 {
		t.Errorf("TotalControls = %d, want 6", report.TotalControls)
	}
	// Covered: buttonAddImage(exact) x2 occurrences, cbServer(exact),
	// logOffMenuItem(byName "Log Off"), useAllImagesButton(exact) = 5.
	// btnUncovered stays uncovered.
	if report.CoveredControls != 5 {
		t.Errorf("CoveredControls = %d, want 5", report.CoveredControls)
	}
	if len(report.Screens) != 2 {
		t.Fatalf("Screens = %d, want 2", len(report.Screens))
	}

	var foundUncovered bool
	for _, sc := range report.Screens {
		for _, c := range sc.Controls {
			if c.TypeName == "Panel" {
				t.Errorf("non-interactive Panel leaked into report: %+v", c)
			}
			if c.ID == "btnUncovered" {
				foundUncovered = true
				if c.Covered {
					t.Error("btnUncovered should not be covered")
				}
			}
		}
	}
	if !foundUncovered {
		t.Error("expected to find btnUncovered in the report")
	}
}

func TestMatch_NilResult(t *testing.T) {
	report := Match(Targets{}, nil)
	if report.TotalControls != 0 || len(report.Screens) != 0 {
		t.Errorf("expected a zero-value report for nil result, got %+v", report)
	}
}
