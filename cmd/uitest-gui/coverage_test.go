package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const coverageTestSession = `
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
      - human: "repeat body should be walked too"
        machine:
          action: repeat
          times: 2
          steps:
            - action: uihook_click
              target: { id: nestedInRepeat }
    validation:
      human: "ok"
      assert:
        - action: assert_uihook
          target: { id: useAllImagesButton }
          state: enabled
`

const coverageTestLocators = `
version: 1
locators:
  - find: "the Administration menu"
    uia:
      name: Administration
    approved: true
`

func TestHandleSessionCoverage(t *testing.T) {
	dir := t.TempDir()
	sessPath := filepath.Join(dir, "sess.yaml")
	if err := os.WriteFile(sessPath, []byte(coverageTestSession), 0644); err != nil {
		t.Fatal(err)
	}
	locPath := filepath.Join(dir, "sess.locators.yaml")
	if err := os.WriteFile(locPath, []byte(coverageTestLocators), 0644); err != nil {
		t.Fatal(err)
	}

	a := &app{}
	req := httptest.NewRequest(http.MethodGet, "/session/coverage?path="+sessPath, nil)
	w := httptest.NewRecorder()
	a.handleSessionCoverage(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var got coverageResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, w.Body.String())
	}

	wantExact := map[string]bool{
		"buttonAddImage":   true,
		"cbServer":         true,
		"nestedInRepeat":   true,
		"useAllImagesButton": true,
	}
	if len(got.Exact) != len(wantExact) {
		t.Errorf("exact = %v, want exactly %v", got.Exact, wantExact)
	}
	for _, id := range got.Exact {
		if !wantExact[id] {
			t.Errorf("unexpected exact id %q", id)
		}
	}

	wantByName := map[string]bool{"Log Off": true, "Administration": true}
	if len(got.ByName) != len(wantByName) {
		t.Errorf("byName = %v, want exactly %v", got.ByName, wantByName)
	}
	for _, n := range got.ByName {
		if !wantByName[n] {
			t.Errorf("unexpected byName %q", n)
		}
	}
}

func TestHandleSessionCoverage_NoPath(t *testing.T) {
	a := &app{}
	req := httptest.NewRequest(http.MethodGet, "/session/coverage", nil)
	w := httptest.NewRecorder()
	a.handleSessionCoverage(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}
