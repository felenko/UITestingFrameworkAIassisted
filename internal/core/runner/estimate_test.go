package runner

import (
	"testing"
	"time"

	"github.com/felenko/uitest/internal/core/session"
)

func stepWithTimeout(d time.Duration) session.Step {
	return session.Step{Human: "step", Timeout: session.D(d)}
}

func newEstimateSession(estimated time.Duration, cases ...session.TestCase) *session.Session {
	return &session.Session{
		Version: 1,
		Session: session.SessionInfo{
			Name:              "Demo",
			EstimatedDuration: session.D(estimated),
			Settings:          session.Settings{DefaultStepTimeout: session.D(15 * time.Second)},
		},
		TestCases: cases,
	}
}

func TestEstimateDuration_FullSelectionUsesSessionTotal(t *testing.T) {
	sess := newEstimateSession(90*time.Second,
		session.TestCase{ID: "A", Steps: []session.Step{stepWithTimeout(time.Second)}},
		session.TestCase{ID: "B", Steps: []session.Step{stepWithTimeout(time.Second)}},
	)
	r := New(sess, Options{}, nil)

	got := r.estimateDuration(sess.TestCases)
	if got != 90*time.Second {
		t.Errorf("estimateDuration = %v, want the recorded session total 90s", got)
	}
}

func TestEstimateDuration_PartialSelectionUsesPerCaseHistory(t *testing.T) {
	sess := newEstimateSession(90*time.Second,
		session.TestCase{ID: "A", LastDuration: session.D(30 * time.Second)},
		session.TestCase{ID: "B", LastDuration: session.D(60 * time.Second)},
	)
	r := New(sess, Options{}, nil)

	// Only case A selected: its own recorded duration should be used verbatim,
	// not a share of the 90s session total.
	got := r.estimateDuration([]session.TestCase{sess.TestCases[0]})
	if got != 30*time.Second {
		t.Errorf("estimateDuration = %v, want case A's recorded 30s", got)
	}
}

func TestEstimateDuration_UnknownCaseProratesRemainderByTimeoutWeight(t *testing.T) {
	// Session total is 100s; case A's own history accounts for 40s, leaving a
	// 60s remainder to split between B and C by their relative timeout weight.
	sess := newEstimateSession(100*time.Second,
		session.TestCase{ID: "A", LastDuration: session.D(40 * time.Second)},
		session.TestCase{ID: "B", Steps: []session.Step{stepWithTimeout(10 * time.Second)}}, // weight 10s
		session.TestCase{ID: "C", Steps: []session.Step{stepWithTimeout(30 * time.Second)}}, // weight 30s
	)
	r := New(sess, Options{}, nil)

	// B alone: weight 10 out of unknown-weight total 40 => 1/4 of the 60s remainder = 15s.
	got := r.estimateDuration([]session.TestCase{sess.TestCases[1]})
	if got != 15*time.Second {
		t.Errorf("estimateDuration(B) = %v, want 15s (1/4 of 60s remainder)", got)
	}

	// C alone: weight 30 out of 40 => 3/4 of 60s = 45s.
	got = r.estimateDuration([]session.TestCase{sess.TestCases[2]})
	if got != 45*time.Second {
		t.Errorf("estimateDuration(C) = %v, want 45s (3/4 of 60s remainder)", got)
	}
}

func TestEstimateDuration_NoHistoryFallsBackToRawTimeoutWeight(t *testing.T) {
	sess := newEstimateSession(0,
		session.TestCase{ID: "A", Steps: []session.Step{stepWithTimeout(5 * time.Second), stepWithTimeout(5 * time.Second)}},
	)
	r := New(sess, Options{}, nil)

	got := r.estimateDuration(sess.TestCases)
	if got != 10*time.Second {
		t.Errorf("estimateDuration = %v, want raw timeout weight 10s", got)
	}
}
