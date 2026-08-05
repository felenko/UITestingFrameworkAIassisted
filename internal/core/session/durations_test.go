package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const durationsFixture = `version: 1
session:
  name: Demo
  application:
    path: notepad.exe
testCases:
  - id: TC-001 # first case
    name: Case One
    steps:
      - human: do a thing
        machine:
          action: wait
          ms: 100
    validation:
      human: it worked
      assert:
        - action: assert_ai
          question: did it work?
  - id: TC-002
    name: Case Two
    steps:
      - human: do another thing
        machine:
          action: wait
          ms: 100
    validation:
      human: it worked
      assert:
        - action: assert_ai
          question: did it work?
`

func writeDurationsFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "session.yaml")
	if err := os.WriteFile(path, []byte(durationsFixture), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func TestSaveDurationsInsertsFields(t *testing.T) {
	path := writeDurationsFixture(t)

	err := SaveDurations(path, 12345*time.Millisecond, map[string]time.Duration{
		"TC-001": 5 * time.Second,
		"TC-002": 7 * time.Second,
	})
	if err != nil {
		t.Fatalf("SaveDurations: %v", err)
	}

	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if got, want := s.Session.EstimatedDuration.Duration, 12345*time.Millisecond; got != want {
		t.Errorf("session estimatedDuration = %v, want %v", got, want)
	}
	if got, want := s.TestCases[0].LastDuration.Duration, 5*time.Second; got != want {
		t.Errorf("TC-001 lastDuration = %v, want %v", got, want)
	}
	if got, want := s.TestCases[1].LastDuration.Duration, 7*time.Second; got != want {
		t.Errorf("TC-002 lastDuration = %v, want %v", got, want)
	}

	// Comments and unrelated content must survive the surgical edit.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !strings.Contains(string(raw), "# first case") {
		t.Errorf("comment was lost by SaveDurations:\n%s", raw)
	}
}

func TestSaveDurationsUpdatesExistingFields(t *testing.T) {
	path := writeDurationsFixture(t)

	if err := SaveDurations(path, 10*time.Second, map[string]time.Duration{"TC-001": 3 * time.Second}); err != nil {
		t.Fatalf("first SaveDurations: %v", err)
	}
	if err := SaveDurations(path, 20*time.Second, map[string]time.Duration{"TC-001": 4 * time.Second}); err != nil {
		t.Fatalf("second SaveDurations: %v", err)
	}

	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if got, want := s.Session.EstimatedDuration.Duration, 20*time.Second; got != want {
		t.Errorf("session estimatedDuration = %v, want %v (should overwrite, not duplicate)", got, want)
	}
	if got, want := s.TestCases[0].LastDuration.Duration, 4*time.Second; got != want {
		t.Errorf("TC-001 lastDuration = %v, want %v", got, want)
	}
}
