//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestCrawlHTTP_EndToEndAgainstDemoApp exercises the /crawl/* HTTP handlers
// against a live UiHooks pipe (the demo app built by dotnet/UiHooks), without
// ever creating a webview window — app.serve() only needs the HTTP mux.
func TestCrawlHTTP_EndToEndAgainstDemoApp(t *testing.T) {
	demoExe, err := filepath.Abs(filepath.Join("..", "..", "dotnet", "UiHooks", "demo", "UiHooksDemo", "bin", "Debug", "net9.0-windows", "UiHooksDemo.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(demoExe); statErr != nil {
		t.Skipf("demo app not built (run dotnet build in dotnet/UiHooks first): %v", statErr)
	}

	const pipeName = "UiHooksGuiCrawlTest"
	cmd := exec.Command(demoExe)
	cmd.Env = append(os.Environ(), "UIHOOKS_PIPE_NAME="+pipeName)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start demo app: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	a := &app{}
	base, err := a.serve()
	if err != nil {
		t.Fatalf("serve: %v", err)
	}

	startBody, _ := json.Marshal(crawlStartRequest{PipeName: pipeName, TimeoutSecond: 15})
	resp, err := http.Post(base+"crawl/start", "application/json", bytes.NewReader(startBody))
	if err != nil {
		t.Fatalf("POST /crawl/start: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /crawl/start status = %d", resp.StatusCode)
	}

	var state map[string]any
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(base + "crawl/state")
		if err != nil {
			t.Fatalf("GET /crawl/state: %v", err)
		}
		_ = json.NewDecoder(r.Body).Decode(&state)
		r.Body.Close()
		if running, _ := state["running"].(bool); !running {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if running, _ := state["running"].(bool); running {
		t.Fatal("crawl did not finish within the deadline")
	}
	if errMsg, _ := state["error"].(string); errMsg != "" {
		t.Fatalf("crawl reported an error: %s", errMsg)
	}
	if hasResult, _ := state["hasResult"].(bool); !hasResult {
		t.Fatalf("state.hasResult = false, want true (state=%v)", state)
	}
	if screens, _ := state["screens"].(float64); screens < 1 {
		t.Fatalf("state.screens = %v, want >= 1", state["screens"])
	}

	resultResp, err := http.Get(base + "crawl/result")
	if err != nil {
		t.Fatalf("GET /crawl/result: %v", err)
	}
	defer resultResp.Body.Close()
	if resultResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /crawl/result status = %d", resultResp.StatusCode)
	}
	var result map[string]any
	if err := json.NewDecoder(resultResp.Body).Decode(&result); err != nil {
		t.Fatalf("decode /crawl/result: %v", err)
	}
	root, _ := result["root"].(map[string]any)
	if root == nil {
		t.Fatalf("result.root missing (result=%v)", result)
	}

	rowsResp, err := http.Get(base + "crawl/rows?id=WpfListView")
	if err != nil {
		t.Fatalf("GET /crawl/rows: %v", err)
	}
	defer rowsResp.Body.Close()
	var rows map[string]any
	if err := json.NewDecoder(rowsResp.Body).Decode(&rows); err != nil {
		t.Fatalf("decode /crawl/rows: %v", err)
	}
	if supported, _ := rows["supported"].(bool); !supported {
		t.Fatalf("/crawl/rows?id=WpfListView supported = false, want true (rows=%v)", rows)
	}
	if data, _ := rows["rows"].([]any); len(data) != 2 {
		t.Fatalf("/crawl/rows?id=WpfListView returned %d rows, want 2", len(data))
	}

	listResp, err := http.Get(base + "crawl/list")
	if err != nil {
		t.Fatalf("GET /crawl/list: %v", err)
	}
	defer listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /crawl/list status = %d", listResp.StatusCode)
	}
}
