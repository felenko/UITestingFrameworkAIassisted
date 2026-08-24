package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/felenko/uitest/internal/core/ai"
	"github.com/felenko/uitest/internal/core/browser"
	"github.com/felenko/uitest/internal/core/platform"
	"github.com/felenko/uitest/internal/core/session"
)

type appProcess struct {
	cmd *exec.Cmd
}

// launchApp starts the configured process and waits for readiness.
func (r *Runner) launchApp(ctx context.Context) error {
	app := r.sess.Session.Application
	path := r.bag.Expand(app.Path)
	args := make([]string, 0, len(app.Args))
	for _, a := range app.Args {
		args = append(args, r.bag.Expand(a))
	}

	r.logf("info", "launching %s %v", path, args)
	cmd := exec.Command(path, args...)
	if app.WorkingDir != "" {
		cmd.Dir = r.bag.Expand(app.WorkingDir)
	}
	// UiHookServer.StartIfEnabled (dotnet/UiHooks/README.md) only listens when
	// UIHOOKS_PIPE_NAME is set in the app's own environment before it starts —
	// derive it from session.uihooks.pipe so a session that declares uihooks
	// doesn't also need the tester to export the var by hand before launch.
	if cfg := r.sess.Session.UiHooks; cfg != nil && cfg.Pipe != "" {
		cmd.Env = append(os.Environ(), "UIHOOKS_PIPE_NAME="+r.bag.Expand(cfg.Pipe))
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %q: %w", path, err)
	}
	r.app = &appProcess{cmd: cmd}
	if cmd.Process != nil {
		r.appPID = uint32(cmd.Process.Pid)
	}

	if err := r.waitForReady(ctx, app); err != nil {
		return err
	}
	r.attachMainWindow()
	return nil
}

func (r *Runner) waitForReady(ctx context.Context, app session.Application) error {
	timeout := r.scale(app.StartupTimeout.Or(session.DefaultStartupTimeout))
	deadline := time.Now().Add(timeout)
	rw := app.ReadyWhen

	if rw == nil {
		// No condition: a short settle delay.
		time.Sleep(r.scale(500 * time.Millisecond))
		return nil
	}
	if rw.Delay.Duration > 0 {
		time.Sleep(r.scale(rw.Delay.Duration))
		return nil
	}

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if rw.Window != nil {
			q := r.readyWindowQuery(rw.Window)
			if w, err := r.drv.FindWindow(q); err == nil {
				r.currentWindow = w
				r.uiPID = r.drv.WindowPID(w)
				r.logf("info", "app ready: window %q found", w.Title())
				r.ensureOnPrimary()
				r.ensureTopmost()
				return nil
			}
		}
		if rw.ForAI != nil {
			ok, _ := r.pollCondition(ctx, rw.ForAI, rw.ForAI.Target, nil, deadline)
			if ok {
				return nil
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("app not ready within %v (readyWhen unmet)", timeout)
}

// attachMainWindow tries to locate the app's primary window when none is set.
func (r *Runner) attachMainWindow() {
	if r.currentWindow != nil {
		return
	}
	rw := r.sess.Session.Application.ReadyWhen
	if rw != nil && rw.Window != nil {
		if w, err := r.drv.FindWindow(r.readyWindowQuery(rw.Window)); err == nil {
			r.currentWindow = w
			r.uiPID = r.drv.WindowPID(w)
			r.ensureOnPrimary()
			r.ensureTopmost()
		}
	}
}

// readyWindowQuery builds a window query from a readyWhen window match.
func (r *Runner) readyWindowQuery(wm *session.WindowMatch) platform.WindowQuery {
	q := platform.WindowQuery{
		Title:    r.bag.Expand(wm.Title),
		Process:  r.bag.Expand(wm.Process),
		Class:    r.bag.Expand(wm.Class),
		Strategy: r.sess.Session.Settings.WindowMatch,
		PID:      r.queryPID(),
	}
	if wm.Process != "" {
		q.Strategy = "process"
	} else if wm.Class != "" {
		q.Strategy = "class"
	}
	return q
}

// ensureBrowser returns the browser driver, opening one on first call.
func (r *Runner) ensureBrowser() (browser.Driver, error) {
	if r.brw != nil {
		return r.brw, nil
	}
	cfg := browser.Config{Type: "chrome"}
	if bc := r.sess.Session.Browser; bc != nil {
		cfg.Type = bc.Type
		cfg.Headless = bc.Headless
		cfg.Executable = bc.Executable
	}
	if cfg.Type == "" {
		cfg.Type = "chrome"
	}
	r.logf("info", "opening browser (%s, headless=%v)", cfg.Type, cfg.Headless)
	brw, err := browser.New(cfg)
	if err != nil {
		return nil, err
	}
	r.brw = brw
	return r.brw, nil
}

// shutdownApp tears the app down per session.application.shutdown.
func (r *Runner) shutdownApp() {
	// Release any topmost pins first so a window left open isn't stuck on top.
	r.restoreTopmost()
	// Close the browser if one was opened during the session.
	if r.brw != nil {
		r.brw.Close()
		r.brw = nil
	}
	if r.app == nil {
		return
	}
	mode := r.sess.Session.Application.Shutdown
	switch mode {
	case "leaveOpen":
		r.logf("info", "leaving app open (shutdown: leaveOpen)")
		return
	case "force":
		r.killApp()
	default: // graceful
		if r.currentWindow != nil {
			r.logf("info", "closing app window gracefully")
			_ = r.drv.CloseWindow(r.currentWindow)
			if r.waitExit(3 * time.Second) {
				return
			}
		}
		r.killApp()
	}
}

// forceKillApp terminates the app under test and clears runner window/process
// state. Used for session recovery after a failed case so the next retry starts
// from a clean launch with no leftover modals or stale HWND bindings.
func (r *Runner) forceKillApp() {
	r.restoreTopmost()
	pids := make(map[uint32]struct{})
	if r.app != nil && r.app.cmd.Process != nil {
		pids[uint32(r.app.cmd.Process.Pid)] = struct{}{}
	}
	if r.appPID != 0 {
		pids[r.appPID] = struct{}{}
	}
	if r.uiPID != 0 {
		pids[r.uiPID] = struct{}{}
	}
	if r.currentWindow != nil {
		if pid := r.drv.WindowPID(r.currentWindow); pid != 0 {
			pids[pid] = struct{}{}
		}
	}
	for pid := range pids {
		r.logf("info", "force-killing app process (pid %d)", pid)
		_ = exec.Command("taskkill", "/PID", strconv.Itoa(int(pid)), "/T", "/F").Run()
	}
	if r.app != nil && r.app.cmd.Process != nil {
		_ = r.app.cmd.Process.Kill()
		_, _ = r.app.cmd.Process.Wait()
	}
	r.app = nil
	r.appPID = 0
	r.uiPID = 0
	r.currentWindow = nil
	r.topmostForced = nil
}

// restartAndRecover kills the app, relaunches it, runs recoverSteps (strict),
// then runs beforeEach (best-effort) so window geometry is pinned before retry.
func (r *Runner) restartAndRecover(ctx context.Context, caseID string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Close the pipe BEFORE killing the host, not after: a named-pipe instance
	// only leaves the kernel once every handle on it is gone, so killing the
	// server while our client handle is still open leaves a half-closed
	// instance behind under the same name. The relaunched app then cannot
	// claim the name (UiHookServer creates it with maxNumberOfServerInstances:
	// 1), and every later connect resolves instantly to the orphan and fails
	// on its first write with "the pipe is being closed". Dropping the cached
	// client here also makes the next uihook_*/assert_uihook command reconnect
	// against the relaunched process's pipe.
	r.closeUiHooks()
	r.forceKillApp()
	if err := r.launchApp(ctx); err != nil {
		return fmt.Errorf("relaunch after case failure: %w", err)
	}
	if err := r.runRecoverSteps(ctx, caseID); err != nil {
		return err
	}
	r.runSessionHook(ctx, caseID, "beforeEach", r.sess.Session.BeforeEach)
	return nil
}

func (r *Runner) killApp() {
	ourPID := 0
	if r.app != nil && r.app.cmd.Process != nil {
		ourPID = r.app.cmd.Process.Pid
	}
	// SAFETY: only force-kill the window's process when it is the very process we
	// launched. Single-instance apps (e.g. Win11 tabbed Notepad) merge our launch
	// into a pre-existing user process; force-killing that would destroy the
	// user's other windows/unsaved work. In that case we never kill the foreign
	// process — we only close our own.
	if r.currentWindow != nil && ourPID != 0 {
		if pid := r.drv.WindowPID(r.currentWindow); pid != 0 && int(pid) == ourPID {
			r.logf("info", "terminating app process (pid %d)", pid)
			_ = exec.Command("taskkill", "/PID", strconv.Itoa(int(pid)), "/T", "/F").Run()
		} else if pid != 0 && int(pid) != ourPID {
			r.logf("warn", "window is owned by a different process (pid %d, not our %d) — not force-killing; leaving it open", pid, ourPID)
		}
	}
	if ourPID != 0 {
		_ = r.app.cmd.Process.Kill()
		_, _ = r.app.cmd.Process.Wait()
	}
}

func (r *Runner) waitExit(d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		_, _ = r.app.cmd.Process.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// doctor verifies the AI provider CLI and screen capture work (docs/02 §2).
func (r *Runner) doctor() (int, error) {
	if r.opts.DryRun {
		return exitOK, nil
	}
	if _, err := r.drv.CaptureScreen(); err != nil {
		return exitSetupC, fmt.Errorf("screen capture not available: %w", err)
	}
	r.logf("debug", "doctor: screen capture OK")

	provider := r.sess.Session.AI.Provider
	if r.opts.Provider != "" {
		provider = r.opts.Provider
	}
	if provider == "" {
		provider = "claude"
	}
	adapter, ok := ai.NewAdapter(provider)
	if !ok {
		return exitSetupC, fmt.Errorf("unknown AI provider %q", provider)
	}
	if !adapter.Available() {
		hint := ""
		if provider == "cursor" {
			hint = fmt.Sprintf(" (looked for %q)", ai.ResolveCursorAgent())
		}
		return exitSetupC, fmt.Errorf("AI provider %q not found%s — assert_ai will fail", provider, hint)
	}
	r.logf("debug", "doctor: AI provider %q OK", provider)
	return exitOK, nil
}

func baselineRel(sessionDir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(sessionDir, p)
}
