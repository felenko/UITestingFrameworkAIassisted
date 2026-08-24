package runner

import (
	"testing"

	"github.com/felenko/uitest/internal/core/event"
	"github.com/felenko/uitest/internal/core/session"
)

// Log events carry the executing case id so the GUI can narrow the live log to
// a single case. Lines emitted between cases stay untagged (session-level).
func TestLogfTagsCurrentCase(t *testing.T) {
	bus := event.New()
	var got []event.Event
	bus.Subscribe(func(e event.Event) {
		if e.Type == event.Log {
			got = append(got, e)
		}
	})
	r := New(&session.Session{}, Options{}, bus)

	r.logf("info", "session level")
	r.curCase = "TC-002"
	r.logf("info", "inside a case")
	r.curCase = ""
	r.logf("info", "after the case")

	if len(got) != 3 {
		t.Fatalf("got %d log events, want 3", len(got))
	}
	for i, want := range []string{"", "TC-002", ""} {
		if got[i].CaseID != want {
			t.Errorf("event %d: caseId = %q, want %q", i, got[i].CaseID, want)
		}
	}
}
