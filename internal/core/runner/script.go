package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/felenko/uitest/internal/core/result"
	"github.com/felenko/uitest/internal/core/session"
)

// scriptExt maps a resolved interpreter to the file extension its script
// should be materialized with.
var scriptExt = map[string]string{
	"powershell": ".ps1",
	"cmd":        ".bat",
	"python":     ".py",
}

// resolveInterpreter picks the interpreter for an execute_script command:
// the explicit `interpreter:` field, else inferred from the path extension,
// else "powershell" for inline script text.
func resolveInterpreter(cmd *session.Command) (string, error) {
	if cmd.Interpreter != "" {
		return strings.ToLower(cmd.Interpreter), nil
	}
	if cmd.Path != "" {
		switch strings.ToLower(filepath.Ext(cmd.Path)) {
		case ".ps1":
			return "powershell", nil
		case ".py":
			return "python", nil
		case ".bat", ".cmd":
			return "cmd", nil
		default:
			return "", fmt.Errorf("execute_script: cannot infer interpreter from path %q; set interpreter explicitly", cmd.Path)
		}
	}
	return "powershell", nil
}

// pythonExecutable finds a usable Python interpreter on PATH.
func pythonExecutable() (string, error) {
	if p, err := exec.LookPath("python"); err == nil {
		return p, nil
	}
	if p, err := exec.LookPath("py"); err == nil {
		return p, nil
	}
	return "", errors.New("execute_script: no python interpreter found on PATH (tried python, py)")
}

// executeScript implements the execute_script action: run an inline or
// external PowerShell/cmd/Python script, expand ${var} in its text/args,
// inject the variable bag as UITEST_VAR_<name> env vars, and optionally
// capture stdout into a variable via store:.
func (r *Runner) executeScript(ctx context.Context, cmd *session.Command, sr *result.Step, caseID string) error {
	interpreter, err := resolveInterpreter(cmd)
	if err != nil {
		return err
	}
	if _, ok := scriptExt[interpreter]; !ok {
		return fmt.Errorf("execute_script: unknown interpreter %q", interpreter)
	}

	scriptPath := r.bag.Expand(cmd.Path)
	if cmd.Script != "" {
		dir := filepath.Join(r.outDir, "scripts")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("execute_script: %w", err)
		}
		name := fmt.Sprintf("%s_step-%02d_execute_script%s", caseID, sr.Index, scriptExt[interpreter])
		scriptPath = filepath.Join(dir, name)
		if err := os.WriteFile(scriptPath, []byte(r.bag.Expand(cmd.Script)), 0o644); err != nil {
			return fmt.Errorf("execute_script: writing script file: %w", err)
		}
	}

	args := make([]string, len(cmd.Args))
	for i, a := range cmd.Args {
		args[i] = r.bag.Expand(a)
	}

	var name string
	var cmdArgs []string
	switch interpreter {
	case "powershell":
		name = "powershell.exe"
		cmdArgs = append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", scriptPath}, args...)
	case "cmd":
		name = "cmd.exe"
		cmdArgs = append([]string{"/C", scriptPath}, args...)
	case "python":
		py, err := pythonExecutable()
		if err != nil {
			return err
		}
		name = py
		cmdArgs = append([]string{scriptPath}, args...)
	}

	timeout := r.scale(cmd.Timeout.Or(30 * time.Second))
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	execCmd := exec.CommandContext(cctx, name, cmdArgs...)
	if cmd.HideWindow {
		hideWindow(execCmd)
	}
	if wd := r.bag.Expand(cmd.WorkingDir); wd != "" {
		execCmd.Dir = wd
	}
	execCmd.Env = os.Environ()
	for k, v := range r.bag.All() {
		execCmd.Env = append(execCmd.Env, fmt.Sprintf("UITEST_VAR_%s=%s", k, v))
	}

	var stdout, stderr bytes.Buffer
	execCmd.Stdout = &stdout
	execCmd.Stderr = &stderr

	runErr := execCmd.Run()

	if cmd.Store != "" {
		value := strings.TrimSpace(stdout.String())
		r.bag.Set(cmd.Store, value)
		r.logf("info", "execute_script stored %s=%q", cmd.Store, value)
	}

	if cctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("execute_script: timed out after %s", timeout)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			if cmd.IgnoreExitCode {
				return nil
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = fmt.Sprintf("exit code %d", exitErr.ExitCode())
			}
			return fmt.Errorf("execute_script: %s", msg)
		}
		return fmt.Errorf("execute_script: %w", runErr)
	}
	return nil
}
