package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/felenko/uitest/internal/core/session"
	"github.com/felenko/uitest/internal/core/uihooks"
)

// uiHooksPipe is the subset of *uihooks.Client the runner needs, mirroring
// crawl.PipeClient's seam style so tests can fake it instead of dialing a
// real named pipe.
type uiHooksPipe interface {
	Snapshot(rootID string) (uihooks.Node, error)
	Get(id string) (value string, ok bool, err error)
	Set(id, value string) (supported bool, err error)
	Click(id string) (supported bool, err error)
	SelectRows(id string, indices []int) (supported bool, err error)
	Rows(id string) (uihooks.ListData, bool, error)
	Windows() ([]uihooks.WindowInfo, error)
	FocusWindow(id string) error
	CloseWindow(id string) (ok bool, err error)
	Close() error
}

// uiHooksConn returns the shared UiHooks pipe client for session.uihooks,
// connecting (and waiting for the pipe to appear) on first use. Subsequent
// uihook_*/assert_uihook commands reuse the same connection for the rest of
// the run; it is closed once in Run's cleanup, mirroring sqlConn.
func (r *Runner) uiHooksConn(ctx context.Context) (uiHooksPipe, error) {
	if r.uihooksClient != nil {
		return r.uihooksClient, nil
	}
	cfg := r.sess.Session.UiHooks
	if cfg == nil || cfg.Pipe == "" {
		return nil, fmt.Errorf("session.uihooks.pipe is not configured")
	}
	timeout := r.scale(cfg.Timeout.Or(30 * time.Second))
	client, err := uihooks.Connect(r.bag.Expand(cfg.Pipe), timeout)
	if err != nil {
		return nil, fmt.Errorf("connecting to uihooks pipe %q: %w", cfg.Pipe, err)
	}
	r.uihooksClient = client
	return client, nil
}

// closeUiHooks closes the shared UiHooks pipe connection, if one was opened.
func (r *Runner) closeUiHooks() {
	if r.uihooksClient != nil {
		r.uihooksClient.Close()
		r.uihooksClient = nil
	}
}

// uiHooksDropOnErr invalidates the cached connection when a pipe RPC fails
// (e.g. "write ...UiHooks: The pipe is being closed" — the .NET-side
// UiHookServer closed its end, most often because the WPF/WinForms root the
// pipe was registered against got torn down and recreated, e.g. by a
// navigation that swaps the hosted view). uiHooksConn only reconnects when
// the cache is nil, so without this a single dead pipe would silently fail
// every uihook_*/assert_uihook command for the rest of the run instead of
// just the ones between here and the next case-failure-triggered relaunch
// (the only other place that calls closeUiHooks). Called with the error from
// a pipe call; always returns that same error unchanged, so call sites can
// wrap it directly: `return r.uiHooksDropOnErr(err)`.
func (r *Runner) uiHooksDropOnErr(err error) error {
	if err != nil {
		r.closeUiHooks()
	}
	return err
}

// uiHookTargetID reads the control id from cmd.Target.id — a separate field
// from Command.ID (used for labelling assert entries) since an assert_uihook
// entry legitimately wants both at once: `id: my-label` to name the check,
// `target: {id: buttonAddImage}` to say what it checks.
func (r *Runner) uiHookTargetID(cmd *session.Command) string {
	if cmd.Target == nil {
		return ""
	}
	return r.bag.Expand(cmd.Target.ID)
}

func (r *Runner) executeUiHookClick(ctx context.Context, cmd *session.Command) error {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return err
	}
	id := r.uiHookTargetID(cmd)
	if id == "" {
		return fmt.Errorf("uihook_click: target.id is required")
	}
	supported, err := c.Click(id)
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_click %q: %w", id, err))
	}
	if !supported {
		return fmt.Errorf("uihook_click %q: control has no click handler", id)
	}
	return nil
}

func (r *Runner) executeUiHookSet(ctx context.Context, cmd *session.Command) error {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return err
	}
	id := r.uiHookTargetID(cmd)
	if id == "" {
		return fmt.Errorf("uihook_set: target.id is required")
	}
	value := r.bag.Expand(cmd.Value)
	supported, err := c.Set(id, value)
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_set %q: %w", id, err))
	}
	if !supported {
		return fmt.Errorf("uihook_set %q: control has no setter", id)
	}
	return nil
}

func (r *Runner) executeUiHookGet(ctx context.Context, cmd *session.Command) error {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return err
	}
	id := r.uiHookTargetID(cmd)
	if id == "" {
		return fmt.Errorf("uihook_get: target.id is required")
	}
	value, ok, err := c.Get(id)
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_get %q: %w", id, err))
	}
	if !ok {
		return fmt.Errorf("uihook_get %q: control has no value accessor", id)
	}
	if cmd.Store != "" {
		r.bag.Set(cmd.Store, value)
		r.logf("info", "uihook_get stored %s=%q", cmd.Store, value)
	}
	return nil
}

func (r *Runner) executeUiHookSelectRows(ctx context.Context, cmd *session.Command) error {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return err
	}
	id := r.uiHookTargetID(cmd)
	if id == "" {
		return fmt.Errorf("uihook_select_rows: target.id is required")
	}
	supported, err := c.SelectRows(id, cmd.Indices)
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_select_rows %q: %w", id, err))
	}
	if !supported {
		return fmt.Errorf("uihook_select_rows %q: control has no row-selection setter", id)
	}
	return nil
}

// uiHookWindowByTitle resolves a currently-open top-level window by title —
// exact match preferred, falling back to substring so a hand-written test
// need not spell out a dialog's exact caption (e.g. "(native dialog)").
func uiHookWindowByTitle(windows []uihooks.WindowInfo, title string) (uihooks.WindowInfo, bool) {
	for _, w := range windows {
		if w.Title == title {
			return w, true
		}
	}
	for _, w := range windows {
		if strings.Contains(w.Title, title) {
			return w, true
		}
	}
	return uihooks.WindowInfo{}, false
}

// executeUiHookFocusWindow retargets subsequent uihook_*/assert_uihook
// commands at the window matching target.window (by title). An empty/omitted
// target resets focus back to the host's default root.
func (r *Runner) executeUiHookFocusWindow(ctx context.Context, cmd *session.Command) error {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return err
	}
	var title string
	if cmd.Target != nil {
		title = r.bag.Expand(cmd.Target.Window)
	}
	if title == "" {
		return r.uiHooksDropOnErr(c.FocusWindow(""))
	}
	windows, err := c.Windows()
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_focus_window: listing windows: %w", err))
	}
	w, ok := uiHookWindowByTitle(windows, title)
	if !ok {
		return fmt.Errorf("uihook_focus_window: no open window matches %q", title)
	}
	return r.uiHooksDropOnErr(c.FocusWindow(w.ID))
}

func (r *Runner) executeUiHookCloseWindow(ctx context.Context, cmd *session.Command) error {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return err
	}
	if cmd.Target == nil || cmd.Target.Window == "" {
		return fmt.Errorf("uihook_close_window: target.window is required")
	}
	title := r.bag.Expand(cmd.Target.Window)
	windows, err := c.Windows()
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_close_window: listing windows: %w", err))
	}
	w, ok := uiHookWindowByTitle(windows, title)
	if !ok {
		return fmt.Errorf("uihook_close_window: no open window matches %q", title)
	}
	closed, err := c.CloseWindow(w.ID)
	if err != nil {
		return r.uiHooksDropOnErr(fmt.Errorf("uihook_close_window %q: %w", title, err))
	}
	if !closed {
		return fmt.Errorf("uihook_close_window %q: window was not open", title)
	}
	return nil
}

// checkUiHook implements the assert_uihook deterministic check: snapshot the
// single control at id (uihooks.Client.Snapshot accepts a non-root id to
// scope the walk to just that subtree, so this is one call, not a full-tree
// search) and evaluate state/equals/contains/rowCount against it — mirroring
// checkElement's combine-and-AND shape.
func (r *Runner) checkUiHook(ctx context.Context, a *session.Command) (bool, string, string, error) {
	c, err := r.uiHooksConn(ctx)
	if err != nil {
		return false, "", "", err
	}
	id := r.uiHookTargetID(a)
	if id == "" {
		return false, "", "", fmt.Errorf("assert_uihook: target.id is required")
	}

	if a.Rows {
		return r.checkUiHookRows(c, a, id)
	}

	node, snapErr := c.Snapshot(id)
	found := snapErr == nil
	if snapErr != nil {
		// snapErr legitimately means "not found" for a well-formed request too (a
		// valid, common assertion outcome, not just a broken connection) — but a
		// dead pipe looks identical from here, and NOT dropping the cache would
		// silently turn every assert_uihook for the rest of the run into a
		// false-but-plausible "not found" instead of a loud reconnect/error.
		r.uiHooksDropOnErr(snapErr)
	}

	verdict := found
	var checks []string

	if a.State != "" {
		checks = append(checks, a.State)
		if found {
			switch strings.ToLower(a.State) {
			case "enabled":
				verdict = verdict && node.IsEnabled
			case "disabled":
				verdict = verdict && !node.IsEnabled
			case "visible":
				verdict = verdict && node.IsVisible
			case "hidden":
				verdict = verdict && !node.IsVisible
			case "selected":
				verdict = verdict && node.IsSelected != nil && *node.IsSelected
			case "unselected":
				verdict = verdict && node.IsSelected != nil && !*node.IsSelected
			}
		} else {
			verdict = false
		}
	}

	val := ""
	if node.Value != nil {
		val = *node.Value
	}
	if a.Equals != "" {
		eq := r.bag.Expand(a.Equals)
		checks = append(checks, fmt.Sprintf("value==%q", eq))
		verdict = verdict && found && val == eq
	}
	if a.Contains != "" {
		sub := r.bag.Expand(a.Contains)
		checks = append(checks, fmt.Sprintf("value contains %q", sub))
		verdict = verdict && found && strings.Contains(val, sub)
	}
	if a.RowCount != nil {
		checks = append(checks, fmt.Sprintf("rowCount == %d", *a.RowCount))
		verdict = verdict && found && node.RowCount != nil && *node.RowCount == *a.RowCount
	}

	question := fmt.Sprintf("uihook element %q exists", id)
	if len(checks) > 0 {
		question = fmt.Sprintf("uihook element %q [%s]", id, strings.Join(checks, ", "))
	}
	observed := "not found"
	if found {
		observed = fmt.Sprintf("enabled=%v visible=%v value=%q", node.IsEnabled, node.IsVisible, val)
		if node.RowCount != nil {
			observed += fmt.Sprintf(" rowCount=%d", *node.RowCount)
		}
	} else if snapErr != nil {
		observed = snapErr.Error()
	}
	return verdict, question, observed, nil
}

// checkUiHookRows implements assert_uihook's rows:true mode: fetch the full
// row/column payload for a list-like control (uihooks.Client.Rows, which —
// unlike Snapshot's single aggregate Value — materializes every cell's
// display text) and evaluate contains/equals against every cell of every
// row, and rowCount against the actual row count. This is the deterministic
// alternative to assert_ai for "did the search actually come back with a
// matching row" (e.g. a name search that must show a "Smith" result), since
// Snapshot's Value on a grid/list control is just the single-selection text,
// not the whole result set.
func (r *Runner) checkUiHookRows(c uiHooksPipe, a *session.Command, id string) (bool, string, string, error) {
	data, supported, err := c.Rows(id)
	found := supported && err == nil
	if err != nil {
		// See checkUiHook's Snapshot call for why any error here (not just an
		// obvious pipe fault) drops the cached connection.
		r.uiHooksDropOnErr(err)
	}

	verdict := found
	var checks []string

	matchRow := -1
	matchCol := -1
	if a.Equals != "" {
		eq := r.bag.Expand(a.Equals)
		checks = append(checks, fmt.Sprintf("a row cell == %q", eq))
		ok := false
		if found {
			for ri, row := range data.Rows {
				for ci, cell := range row {
					if cell == eq {
						ok, matchRow, matchCol = true, ri, ci
						break
					}
				}
				if ok {
					break
				}
			}
		}
		verdict = verdict && ok
	}
	if a.Contains != "" {
		sub := r.bag.Expand(a.Contains)
		checks = append(checks, fmt.Sprintf("a row cell contains %q", sub))
		ok := false
		if found {
			for ri, row := range data.Rows {
				for ci, cell := range row {
					if strings.Contains(cell, sub) {
						ok, matchRow, matchCol = true, ri, ci
						break
					}
				}
				if ok {
					break
				}
			}
		}
		verdict = verdict && ok
	}
	if a.RowCount != nil {
		checks = append(checks, fmt.Sprintf("rowCount == %d", *a.RowCount))
		verdict = verdict && found && len(data.Rows) == *a.RowCount
	}

	question := fmt.Sprintf("uihook rows %q exist", id)
	if len(checks) > 0 {
		question = fmt.Sprintf("uihook rows %q [%s]", id, strings.Join(checks, ", "))
	}
	observed := "not found (control has no row accessor, or a lookup error)"
	if err != nil {
		observed = err.Error()
	} else if found {
		observed = fmt.Sprintf("columns=%v rowCount=%d", data.Columns, len(data.Rows))
		if matchRow >= 0 {
			observed += fmt.Sprintf(" matched row=%d col=%d %q", matchRow, matchCol, data.Rows[matchRow][matchCol])
		}
	}
	return verdict, question, observed, nil
}
