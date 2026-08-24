package runner

import (
	"context"
	"testing"

	"github.com/felenko/uitest/internal/core/session"
	"github.com/felenko/uitest/internal/core/uihooks"
)

// fakeUiHooksPipe is an in-memory uiHooksPipe for exercising the runner's
// uihook_*/assert_uihook commands without a real named pipe.
type fakeUiHooksPipe struct {
	nodes         map[string]uihooks.Node
	values        map[string]string
	clickable     map[string]bool
	setSupported  map[string]bool
	rowsSupported map[string]bool
	listData      map[string]uihooks.ListData
	windows       []uihooks.WindowInfo

	lastSetID, lastSetValue string
	lastSelectID            string
	lastSelectIndices       []int
	lastFocusID             string
	closed                  bool
	closedWindowID          string
}

func (f *fakeUiHooksPipe) Snapshot(rootID string) (uihooks.Node, error) {
	n, ok := f.nodes[rootID]
	if !ok {
		return uihooks.Node{}, errNotFound(rootID)
	}
	return n, nil
}

func (f *fakeUiHooksPipe) Get(id string) (string, bool, error) {
	v, ok := f.values[id]
	if !ok {
		return "", false, nil
	}
	return v, true, nil
}

func (f *fakeUiHooksPipe) Set(id, value string) (bool, error) {
	f.lastSetID, f.lastSetValue = id, value
	return f.setSupported[id], nil
}

func (f *fakeUiHooksPipe) Click(id string) (bool, error) {
	return f.clickable[id], nil
}

func (f *fakeUiHooksPipe) SelectRows(id string, indices []int) (bool, error) {
	f.lastSelectID, f.lastSelectIndices = id, indices
	return f.rowsSupported[id], nil
}

func (f *fakeUiHooksPipe) Rows(id string) (uihooks.ListData, bool, error) {
	data, ok := f.listData[id]
	if !ok {
		return uihooks.ListData{}, false, nil
	}
	return data, true, nil
}

func (f *fakeUiHooksPipe) Windows() ([]uihooks.WindowInfo, error) {
	return f.windows, nil
}

func (f *fakeUiHooksPipe) FocusWindow(id string) error {
	f.lastFocusID = id
	return nil
}

func (f *fakeUiHooksPipe) CloseWindow(id string) (bool, error) {
	f.closedWindowID = id
	for _, w := range f.windows {
		if w.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeUiHooksPipe) Close() error {
	f.closed = true
	return nil
}

type notFoundErr string

func (e notFoundErr) Error() string { return "No element with id " + string(e) }
func errNotFound(id string) error   { return notFoundErr(id) }

func newTestRunnerWithPipe(f *fakeUiHooksPipe) *Runner {
	sess := &session.Session{Session: session.SessionInfo{}, Variables: map[string]string{}}
	r := New(sess, Options{}, nil)
	r.uihooksClient = f
	return r
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
func intPtr(i int) *int       { return &i }

// cmdWithID builds a Command whose uihook target is id, optionally overlaying
// extra fields (Value, Store, Indices, State, RowCount, ...) via with.
func cmdWithID(id string, with session.Command) *session.Command {
	c := with
	c.Target = &session.Target{ID: id}
	return &c
}

func TestUiHookClick(t *testing.T) {
	f := &fakeUiHooksPipe{clickable: map[string]bool{"btnOK": true}}
	r := newTestRunnerWithPipe(f)

	if err := r.executeUiHookClick(context.Background(), cmdWithID("btnOK", session.Command{})); err != nil {
		t.Fatalf("expected click to succeed, got %v", err)
	}
	if err := r.executeUiHookClick(context.Background(), cmdWithID("btnMissing", session.Command{})); err == nil {
		t.Fatal("expected error for a control with no click handler")
	}
	if err := r.executeUiHookClick(context.Background(), &session.Command{}); err == nil {
		t.Fatal("expected error when target.id is empty")
	}
}

func TestUiHookSetAndGet(t *testing.T) {
	f := &fakeUiHooksPipe{
		setSupported: map[string]bool{"txtName": true},
		values:       map[string]string{"txtName": "Alice"},
	}
	r := newTestRunnerWithPipe(f)

	if err := r.executeUiHookSet(context.Background(), cmdWithID("txtName", session.Command{Value: "Bob"})); err != nil {
		t.Fatalf("expected set to succeed, got %v", err)
	}
	if f.lastSetID != "txtName" || f.lastSetValue != "Bob" {
		t.Errorf("Set called with (%q,%q), want (txtName,Bob)", f.lastSetID, f.lastSetValue)
	}

	if err := r.executeUiHookGet(context.Background(), cmdWithID("txtName", session.Command{Store: "capturedName"})); err != nil {
		t.Fatalf("expected get to succeed, got %v", err)
	}
	if got := r.bag.Expand("${capturedName}"); got != "Alice" {
		t.Errorf("stored var = %q, want Alice", got)
	}

	if err := r.executeUiHookGet(context.Background(), cmdWithID("noSuchControl", session.Command{})); err == nil {
		t.Fatal("expected error for a control with no value accessor")
	}
}

func TestUiHookSelectRows(t *testing.T) {
	f := &fakeUiHooksPipe{rowsSupported: map[string]bool{"grid": true}}
	r := newTestRunnerWithPipe(f)

	if err := r.executeUiHookSelectRows(context.Background(), cmdWithID("grid", session.Command{Indices: []int{0, 2}})); err != nil {
		t.Fatalf("expected select_rows to succeed, got %v", err)
	}
	if len(f.lastSelectIndices) != 2 || f.lastSelectIndices[0] != 0 || f.lastSelectIndices[1] != 2 {
		t.Errorf("SelectRows called with %v, want [0 2]", f.lastSelectIndices)
	}
}

func TestCheckUiHook(t *testing.T) {
	f := &fakeUiHooksPipe{
		nodes: map[string]uihooks.Node{
			"tsbSave": {ID: "tsbSave", IsEnabled: false, IsVisible: true, Value: strPtr("")},
			"grid":    {ID: "grid", IsEnabled: true, IsVisible: true, RowCount: intPtr(3)},
		},
	}
	r := newTestRunnerWithPipe(f)

	verdict, _, _, err := r.checkUiHook(context.Background(), cmdWithID("tsbSave", session.Command{State: "disabled"}))
	if err != nil || !verdict {
		t.Fatalf("tsbSave disabled: verdict=%v err=%v, want true/nil", verdict, err)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("tsbSave", session.Command{State: "enabled"}))
	if err != nil || verdict {
		t.Fatalf("tsbSave enabled: verdict=%v err=%v, want false/nil", verdict, err)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("grid", session.Command{RowCount: intPtr(3)}))
	if err != nil || !verdict {
		t.Fatalf("grid rowCount==3: verdict=%v err=%v, want true/nil", verdict, err)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("grid", session.Command{RowCount: intPtr(5)}))
	if err != nil || verdict {
		t.Fatalf("grid rowCount==5: verdict=%v err=%v, want false/nil", verdict, err)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("doesNotExist", session.Command{}))
	if err != nil || verdict {
		t.Fatalf("missing control: verdict=%v err=%v, want false/nil", verdict, err)
	}
}

func TestCheckUiHookRows(t *testing.T) {
	f := &fakeUiHooksPipe{
		listData: map[string]uihooks.ListData{
			"alertsDataGrid": {
				Columns: []string{"SIN Number", "Name"},
				Rows: [][]string{
					{"1001", "Doe, John"},
					{"1002", "Smith, Jane"},
				},
			},
		},
	}
	r := newTestRunnerWithPipe(f)

	verdict, _, observed, err := r.checkUiHook(context.Background(), cmdWithID("alertsDataGrid", session.Command{Rows: true, Contains: "Smith"}))
	if err != nil || !verdict {
		t.Fatalf("rows contains Smith: verdict=%v err=%v, want true/nil (observed=%q)", verdict, err, observed)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("alertsDataGrid", session.Command{Rows: true, Contains: "Nobody"}))
	if err != nil || verdict {
		t.Fatalf("rows contains Nobody: verdict=%v err=%v, want false/nil", verdict, err)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("alertsDataGrid", session.Command{Rows: true, RowCount: intPtr(2)}))
	if err != nil || !verdict {
		t.Fatalf("rows rowCount==2: verdict=%v err=%v, want true/nil", verdict, err)
	}

	verdict, _, _, err = r.checkUiHook(context.Background(), cmdWithID("noSuchGrid", session.Command{Rows: true, Contains: "Smith"}))
	if err != nil || verdict {
		t.Fatalf("rows on unsupported control: verdict=%v err=%v, want false/nil", verdict, err)
	}
}

func TestUiHookFocusAndCloseWindow(t *testing.T) {
	f := &fakeUiHooksPipe{windows: []uihooks.WindowInfo{
		{ID: "0x1001", Title: "Image Acquisition", TypeName: "ImageAcquisitionForm"},
		{ID: "0x1002", Title: "New SIN Alert", TypeName: "SSinAlertFormWpf"},
	}}
	r := newTestRunnerWithPipe(f)

	if err := r.executeUiHookFocusWindow(context.Background(), &session.Command{Target: &session.Target{Window: "Image Acquisition"}}); err != nil {
		t.Fatalf("expected focus_window to succeed, got %v", err)
	}
	if f.lastFocusID != "0x1001" {
		t.Errorf("FocusWindow called with %q, want 0x1001", f.lastFocusID)
	}

	// Substring fallback.
	if err := r.executeUiHookFocusWindow(context.Background(), &session.Command{Target: &session.Target{Window: "SIN Alert"}}); err != nil {
		t.Fatalf("expected substring focus_window to succeed, got %v", err)
	}
	if f.lastFocusID != "0x1002" {
		t.Errorf("FocusWindow called with %q, want 0x1002 (substring match)", f.lastFocusID)
	}

	// Empty target resets to main root ("").
	if err := r.executeUiHookFocusWindow(context.Background(), &session.Command{}); err != nil {
		t.Fatalf("expected empty-target focus_window to succeed, got %v", err)
	}
	if f.lastFocusID != "" {
		t.Errorf("FocusWindow called with %q, want empty string (reset to root)", f.lastFocusID)
	}

	if err := r.executeUiHookCloseWindow(context.Background(), &session.Command{Target: &session.Target{Window: "Image Acquisition"}}); err != nil {
		t.Fatalf("expected close_window to succeed, got %v", err)
	}
	if f.closedWindowID != "0x1001" {
		t.Errorf("CloseWindow called with %q, want 0x1001", f.closedWindowID)
	}

	if err := r.executeUiHookCloseWindow(context.Background(), &session.Command{Target: &session.Target{Window: "No Such Window"}}); err == nil {
		t.Fatal("expected error when no window matches")
	}
}
