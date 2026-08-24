// Package session defines the TestSession.yaml data model (docs/03), plus
// loading, default-resolution, and validation of session files.
package session

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Session is the root of a TestSession.yaml file.
type Session struct {
	Version   int               `yaml:"version"`
	Session   SessionInfo       `yaml:"session"`
	Variables map[string]string `yaml:"variables"`
	TestCases []TestCase        `yaml:"testCases"`

	// SourcePath is the file the session was loaded from (set by Load).
	SourcePath string `yaml:"-"`
}

// SessionInfo holds the app-under-test and global settings.
type SessionInfo struct {
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Application Application    `yaml:"application"`
	Browser     *BrowserConfig `yaml:"browser"` // optional; opens a browser for web automation
	Database    *Database      `yaml:"database"`
	UiHooks     *UiHooksConfig `yaml:"uihooks"` // optional; enables uihook_*/assert_uihook commands
	AI          AI             `yaml:"ai"`
	Settings    Settings       `yaml:"settings"`

	// Session-level lifecycle hooks (run outside any single test case). Setup
	// runs once after the app is ready; BeforeEach/AfterEach wrap every test
	// case. All are BEST-EFFORT: their step failures are logged but never change
	// a case verdict — they exist to bootstrap shared state (e.g. pin the main
	// window's geometry so window-relative coordinates stay valid) and may
	// legitimately no-op (e.g. before login the main shell window doesn't exist).
	Setup      []Step `yaml:"setup"`
	BeforeEach []Step `yaml:"beforeEach"`
	AfterEach  []Step `yaml:"afterEach"`

	// RecoverSteps run after a kill-and-relaunch when recoverOnCaseFailure is on
	// and a case failed. Restores session state the cases depend on (e.g. log in
	// after a clean restart) before the failed case is retried once.
	RecoverSteps []Step `yaml:"recoverSteps"`

	// EstimatedDuration is the wall-clock time the last full run (every case
	// selected, not cancelled) took, start to finish. The runner writes this
	// back automatically after such a run; it is never set by hand. Used to
	// show an ETA before/during the next run. Zero if no full run has
	// completed yet.
	EstimatedDuration Duration `yaml:"estimatedDuration"`
}

// Database configures a direct SQL connection used by the query_sql,
// execute_sql, and assert_sql commands for deterministic backend checks
// alongside the UI-driven ones. Server/Database/User/Password support
// ${var} interpolation, so credentials can come from `variables:` or
// credentials.yaml rather than being hard-coded here.
type Database struct {
	Driver                 string   `yaml:"driver"`                 // currently only "mssql"
	Server                 string   `yaml:"server"`                 // host, host:port, or host\instance
	Database               string   `yaml:"database"`               // database name
	User                   string   `yaml:"user"`
	Password               string   `yaml:"password"`
	Encrypt                string   `yaml:"encrypt"`                // disable | false | true | mandatory (default: disable)
	TrustServerCertificate *bool    `yaml:"trustServerCertificate"` // default true when encrypt is not "disable"
	Timeout                Duration `yaml:"timeout"`                // connection timeout (default 15s)
}

// UiHooksConfig configures the UiHooks named-pipe connection used by the
// uihook_click/uihook_set/uihook_get/uihook_select_rows/uihook_focus_window/
// uihook_close_window/assert_uihook commands — a deterministic, ID-based
// alternative to UIA/coordinate targeting for apps that embed
// UiHookServer.StartIfEnabled (dotnet/UiHooks/README.md). Pipe supports
// ${var} interpolation. The connection is opened lazily on the first such
// command and reused for the rest of the run.
type UiHooksConfig struct {
	Pipe    string   `yaml:"pipe"`    // matches UIHOOKS_PIPE_NAME on the app under test
	Timeout Duration `yaml:"timeout"` // how long to wait for the pipe to appear (default 30s)
}

// Application describes the program under test.
type Application struct {
	Path           string     `yaml:"path"`
	Args           StringList `yaml:"args"`
	WorkingDir     string     `yaml:"workingDir"`
	StartupTimeout Duration   `yaml:"startupTimeout"`
	ReadyWhen      *ReadyWhen `yaml:"readyWhen"`
	Shutdown       string     `yaml:"shutdown"` // graceful | force | leaveOpen
}

// AI holds the assertion-engine provider configuration.
type AI struct {
	Provider string   `yaml:"provider"` // claude | codex | cursor
	Model    string   `yaml:"model"`
	Timeout  Duration `yaml:"timeout"`
	Retries  int      `yaml:"retries"`
	Samples  int      `yaml:"samples"`
}

// Settings holds global runner settings.
type Settings struct {
	OutDir              string   `yaml:"outDir"`
	DefaultStepTimeout  Duration `yaml:"defaultStepTimeout"`
	FailFast            bool     `yaml:"failFast"`
	ScreenshotOnFailure bool     `yaml:"screenshotOnFailure"`
	WindowMatch         string   `yaml:"windowMatch"`     // title | process | class
	CoordinateSpace     string   `yaml:"coordinateSpace"` // window | screen
	DPIAware            bool     `yaml:"dpiAware"`

	// --- self-correcting actuation defaults ---
	AutoSettle           *bool    `yaml:"autoSettle"`           // settle + auto-verify each action (default true)
	SettleTimeout        Duration `yaml:"settleTimeout"`        // max wait for readiness/verify (default 5s)
	SettleInterval       Duration `yaml:"settleInterval"`       // poll / stability interval (default 250ms)
	DefaultActionRetries int      `yaml:"defaultActionRetries"` // action re-attempts when verify fails (default 2)
	AIEscalation         *bool    `yaml:"aiEscalation"`         // AI diagnosis when cheap retries exhaust (default true)
	FocusGuard           *bool    `yaml:"focusGuard"`           // activate target + detect user intervention before each input action (default true)
	ForceTopmost         *bool    `yaml:"forceTopmost"`         // keep the bound window above non-topmost windows so it can't be occluded (default true)
	ForcePrimaryDisplay  *bool    `yaml:"forcePrimaryDisplay"`  // pull the app window onto the primary monitor when it drifts to a secondary display (default true)
	RecoverOnCaseFailure *bool    `yaml:"recoverOnCaseFailure"` // on case fail: kill app, relaunch, recoverSteps+beforeEach, retry once (default false)
}

// TestCase is a named scenario: ordered steps plus a final validation.
type TestCase struct {
	ID          string     `yaml:"id"`
	Name        string     `yaml:"name"`
	Description string     `yaml:"description"`
	Folder      string     `yaml:"folder"` // optional "/"-separated group path for organizing cases
	Tags        StringList `yaml:"tags"`
	FailFast    *bool      `yaml:"failFast"`
	Retries     int        `yaml:"retries"`

	Setup      []Step     `yaml:"setup"`
	Steps      []Step     `yaml:"steps"`
	Validation Validation `yaml:"validation"`
	Teardown   []Step     `yaml:"teardown"` // legacy name; prefer cleanup
	Cleanup    []Step     `yaml:"cleanup"`  // always runs after validation; restores state for the next case

	// LastDuration is how long this case took during the last full run
	// (docs/03). The runner writes this back automatically; it is never set
	// by hand. Used, together with step timeouts, to estimate ETA when only
	// a subset of cases is selected. Zero if never recorded.
	LastDuration Duration `yaml:"lastDuration"`
}

// Step is the two-faced unit: a `human` intent plus one or more `machine`
// commands.
type Step struct {
	Human   string    `yaml:"human"`
	Machine []Command `yaml:"machine"`

	Timeout           Duration `yaml:"timeout"`
	Retries           int      `yaml:"retries"`
	ContinueOnFailure bool     `yaml:"continueOnFailure"`
}

// stepAlias mirrors Step but with a raw machine node so we can accept both a
// single command mapping and a list of commands.
type stepAlias struct {
	Human             string    `yaml:"human"`
	Machine           yaml.Node `yaml:"machine"`
	Timeout           Duration  `yaml:"timeout"`
	Retries           int       `yaml:"retries"`
	ContinueOnFailure bool      `yaml:"continueOnFailure"`
}

func (s *Step) UnmarshalYAML(node *yaml.Node) error {
	var a stepAlias
	if err := node.Decode(&a); err != nil {
		return err
	}
	s.Human = a.Human
	s.Timeout = a.Timeout
	s.Retries = a.Retries
	s.ContinueOnFailure = a.ContinueOnFailure

	cmds, err := decodeCommands(&a.Machine)
	if err != nil {
		return fmt.Errorf("step %q: %w", a.Human, err)
	}
	s.Machine = cmds
	return nil
}

// decodeCommands accepts a single mapping or a sequence of mappings.
func decodeCommands(node *yaml.Node) ([]Command, error) {
	if node == nil || node.Kind == 0 {
		return nil, nil
	}
	switch node.Kind {
	case yaml.MappingNode:
		var c Command
		if err := node.Decode(&c); err != nil {
			return nil, err
		}
		return []Command{c}, nil
	case yaml.SequenceNode:
		var cs []Command
		if err := node.Decode(&cs); err != nil {
			return nil, err
		}
		return cs, nil
	default:
		return nil, fmt.Errorf("machine must be a command or a list of commands")
	}
}

// Validation is the pass/fail decision for a case.
type Validation struct {
	Human  string    `yaml:"human"`
	Assert []Command `yaml:"assert"`
}

// Command is a single action with all possible arguments across the catalog
// (docs/02 §3). Only the fields relevant to `action` are used.
type Command struct {
	Action string `yaml:"action"`

	// Targets / geometry.
	Target *Target `yaml:"target"`
	From   *Target `yaml:"from"`
	To     *Target `yaml:"to"`

	// Mouse.
	Button string `yaml:"button"` // left | right | middle
	Count  int    `yaml:"count"`
	DX     int    `yaml:"dx"`
	DY     int    `yaml:"dy"`

	// Keyboard.
	Text           string     `yaml:"text"`
	PerCharDelayMs int        `yaml:"perCharDelayMs"`
	Keys           StringList `yaml:"keys"`
	Key            string     `yaml:"key"`

	// Wait.
	MS    Duration `yaml:"ms"`
	ForAI *ForAI   `yaml:"forAI"`

	// launch_app / window. Path and Args are shared with execute_script (an
	// external script file and its arguments); WorkingDir is shared too.
	Path       string     `yaml:"path"`
	Args       StringList `yaml:"args"`
	WorkingDir string     `yaml:"workingDir"`
	ReadyWhen  *ReadyWhen `yaml:"readyWhen"`
	X          int        `yaml:"x"`
	Y          int        `yaml:"y"`
	Width      int        `yaml:"width"`
	Height     int        `yaml:"height"`

	// Observation / assertion.
	Save     string `yaml:"save"`
	Question string `yaml:"question"`
	Expect   string `yaml:"expect"` // yes | no
	Store    string `yaml:"store"`
	Baseline string `yaml:"baseline"`

	// Deterministic assertions (assert_window | assert_element | assert_dialog | assert_uihook).
	// These read the UI Automation tree / window list / UiHooks pipe directly — no AI cost.
	State    string     `yaml:"state"`    // assert_element: enabled|disabled|selected|checked|unchecked. assert_uihook: enabled|disabled|visible|hidden|selected|unselected
	Equals   string     `yaml:"equals"`   // assert_element / assert_dom attr / assert_uihook: expected value
	Contains string     `yaml:"contains"` // assert_element / assert_dom / assert_uihook: value/text must contain this
	Buttons  StringList `yaml:"buttons"`  // assert_dialog: the dialog must expose buttons with these names

	// Web / DOM commands (navigate | assert_dom | read_dom | js_exec).
	// mouse_click and type_text also route to the browser when target.selector is set.
	// Note: Text (above, yaml:"text") is shared with type_text and used by assert_dom
	// as the expected innerText value.
	URL      string `yaml:"url"`      // navigate: destination URL
	Selector string `yaml:"selector"` // assert_dom / read_dom: CSS selector (alternative to target.selector)
	XPath    string `yaml:"xpath"`    // assert_dom / read_dom: XPath expression
	Value    string `yaml:"value"`    // assert_dom: .value must equal this. uihook_set: the value to write
	Attr     string `yaml:"attr"`     // assert_dom / read_dom: attribute name to check or read
	Property string `yaml:"property"` // read_dom: which property to read — text | value | attr (default: text)
	Script   string `yaml:"script"`   // js_exec: JavaScript expression or statement block

	// Database commands (query_sql | execute_sql | assert_sql). Query runs
	// against session.database; Params are bound as named SQL parameters
	// (never string-concatenated) so values can't break out of the query.
	// Column selects which result column a scalar check/store reads (default:
	// the first column). RowCount is an exact expected row count for
	// assert_sql, or an exact expected row count for assert_uihook (a
	// list/grid control's RowCount, from UiHooks.ElementSnapshot — or, when
	// Rows is set, the actual number of rows returned by UiHooks.Client.Rows).
	Query    string            `yaml:"query"`
	Params   map[string]string `yaml:"params"`
	Column   string            `yaml:"column"`
	RowCount *int              `yaml:"rowCount"`

	// assert_uihook: when true, Equals/Contains/RowCount are evaluated against
	// the target list/grid's full row/column data (UiHooks.Client.Rows — every
	// cell's display text) instead of the target's single aggregate Value —
	// e.g. confirming a search actually returned a row containing a given
	// name, not just that the grid control exists.
	Rows bool `yaml:"rows"`

	// Identity / labelling (used mostly on assert entries).
	ID    string `yaml:"id"`
	Human string `yaml:"human"`

	// uihook_select_rows: zero-based row indices to select (replaces the
	// current selection). Empty/omitted clears the selection.
	Indices []int `yaml:"indices"`

	// Per-command overrides.
	Provider string   `yaml:"provider"`
	Timeout  Duration `yaml:"timeout"`
	Retries  *int     `yaml:"retries"`
	Samples  *int     `yaml:"samples"`

	// --- self-correcting actuation (cost-ordered escalation) ---
	UIA           *UIAQuery  `yaml:"uia"`           // locate via UI Automation (Phase 2)
	Find          string     `yaml:"find"`          // locate by description: cached locator, else AI locate + harvest (Phase 3)
	WaitBefore    *Condition `yaml:"waitBefore"`    // precondition: target ready before acting
	Verify        *Condition `yaml:"verify"`        // postcondition: the action had its effect
	ActionRetries *int       `yaml:"actionRetries"` // re-attempts of the action when Verify fails

	// --- repeat action ---
	// Exactly one of Times, While, or Until should be set.
	// Timeout caps the total loop duration regardless of which exit form is used.
	Times    int        `yaml:"times"`    // run body exactly N times
	While    *Condition `yaml:"while"`    // keep running while condition holds (checked before each body)
	Until    *Condition `yaml:"until"`    // keep running until condition becomes true (checked after each body)
	Grace    Duration   `yaml:"grace"`    // for while/until: tolerate the exit condition for this long before stopping
	Interval Duration   `yaml:"interval"` // minimum delay between repeat iterations / wait_for poll interval
	Steps    []Command  `yaml:"steps"`    // body commands executed each iteration
	Strict   bool       `yaml:"strict"`   // if true, a body command error stops the whole repeat (default: breaks current iteration only)

	// --- wait_for action ---
	WaitCondition *Condition `yaml:"condition"` // condition to poll until true
	Optional      bool       `yaml:"optional"`  // if true, a timeout is not an error

	// --- execute_script action ---
	// Exactly one of Script (inline) or Path (external script file) is
	// required. Script is shared with js_exec (browser JS) — here it holds
	// shell/PowerShell/Python source instead. Args/WorkingDir/Store/Timeout
	// are shared with launch_app/read_text_ai and mean the same thing here.
	Interpreter    string `yaml:"interpreter"`    // powershell | cmd | python (default: inferred from path extension, else powershell)
	IgnoreExitCode bool   `yaml:"ignoreExitCode"` // if true, a non-zero exit code does not fail the step
	HideWindow     bool   `yaml:"hideWindow"`     // if true, run the interpreter without a visible console window (default: false, visible)
}
