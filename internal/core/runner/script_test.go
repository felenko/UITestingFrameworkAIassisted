package runner

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/felenko/uitest/internal/core/event"
	"github.com/felenko/uitest/internal/core/result"
	"github.com/felenko/uitest/internal/core/session"
)

func newTestRunner(t *testing.T, vars map[string]string) *Runner {
	t.Helper()
	sess := &session.Session{Variables: vars}
	r := New(sess, Options{}, event.New())
	r.outDir = t.TempDir()
	return r
}

func TestExecuteScriptInlinePowerShellStore(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not on PATH")
	}
	r := newTestRunner(t, nil)
	sr := &result.Step{Index: 0}
	cmd := &session.Command{
		Action: "execute_script",
		Script: "Write-Output 'hello'",
		Store:  "greeting",
	}
	if err := r.executeScript(context.Background(), cmd, sr, "TC1"); err != nil {
		t.Fatalf("executeScript: %v", err)
	}
	got, ok := r.bag.Get("greeting")
	if !ok || got != "hello" {
		t.Errorf("greeting = %q, %v; want %q, true", got, ok, "hello")
	}
}

func TestExecuteScriptExitCodeFailsStepByDefault(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not on PATH")
	}
	r := newTestRunner(t, nil)
	sr := &result.Step{Index: 0}
	cmd := &session.Command{
		Action: "execute_script",
		Script: "exit 1",
	}
	if err := r.executeScript(context.Background(), cmd, sr, "TC1"); err == nil {
		t.Fatal("expected error for non-zero exit code")
	}
}

func TestExecuteScriptIgnoreExitCode(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not on PATH")
	}
	r := newTestRunner(t, nil)
	sr := &result.Step{Index: 0}
	cmd := &session.Command{
		Action:         "execute_script",
		Script:         "exit 1",
		IgnoreExitCode: true,
	}
	if err := r.executeScript(context.Background(), cmd, sr, "TC1"); err != nil {
		t.Fatalf("expected no error with ignoreExitCode, got: %v", err)
	}
}

func TestExecuteScriptHideWindow(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not on PATH")
	}
	r := newTestRunner(t, nil)
	sr := &result.Step{Index: 0}
	cmd := &session.Command{
		Action:     "execute_script",
		Script:     "Write-Output 'hidden'",
		Store:      "out",
		HideWindow: true,
	}
	if err := r.executeScript(context.Background(), cmd, sr, "TC1"); err != nil {
		t.Fatalf("executeScript with hideWindow: %v", err)
	}
	got, ok := r.bag.Get("out")
	if !ok || got != "hidden" {
		t.Errorf("out = %q, %v; want %q, true", got, ok, "hidden")
	}
}

func TestExecuteScriptEnvVarInjection(t *testing.T) {
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not on PATH")
	}
	r := newTestRunner(t, map[string]string{"myvar": "hello-env"})
	sr := &result.Step{Index: 0}
	cmd := &session.Command{
		Action: "execute_script",
		Script: "Write-Output $env:UITEST_VAR_myvar",
		Store:  "captured",
	}
	if err := r.executeScript(context.Background(), cmd, sr, "TC1"); err != nil {
		t.Fatalf("executeScript: %v", err)
	}
	got, _ := r.bag.Get("captured")
	if got != "hello-env" {
		t.Errorf("captured = %q, want %q", got, "hello-env")
	}
}

func TestExecuteScriptExternalPythonFile(t *testing.T) {
	py, err := pythonExecutable()
	if err != nil {
		t.Skip("no python interpreter on PATH")
	}
	_ = py
	r := newTestRunner(t, nil)
	sr := &result.Step{Index: 0}
	scriptPath := r.outDir + "/hello.py"
	if err := os.WriteFile(scriptPath, []byte("print('py-hello')"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cmd := &session.Command{
		Action:      "execute_script",
		Path:        scriptPath,
		Interpreter: "python",
		Store:       "out",
	}
	if err := r.executeScript(context.Background(), cmd, sr, "TC1"); err != nil {
		t.Fatalf("executeScript: %v", err)
	}
	got, _ := r.bag.Get("out")
	if got != "py-hello" {
		t.Errorf("out = %q, want %q", got, "py-hello")
	}
}

func TestResolveInterpreter(t *testing.T) {
	cases := []struct {
		cmd  session.Command
		want string
	}{
		{session.Command{Script: "x"}, "powershell"},
		{session.Command{Path: "run.ps1"}, "powershell"},
		{session.Command{Path: "run.py"}, "python"},
		{session.Command{Path: "run.bat"}, "cmd"},
		{session.Command{Path: "run.cmd"}, "cmd"},
		{session.Command{Interpreter: "Python", Script: "x"}, "python"},
	}
	for _, c := range cases {
		got, err := resolveInterpreter(&c.cmd)
		if err != nil {
			t.Errorf("resolveInterpreter(%+v): %v", c.cmd, err)
			continue
		}
		if got != c.want {
			t.Errorf("resolveInterpreter(%+v) = %q, want %q", c.cmd, got, c.want)
		}
	}
}
