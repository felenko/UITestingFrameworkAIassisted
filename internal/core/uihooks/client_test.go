package uihooks

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// deadConn models the failure this package exists to survive: a pipe whose
// server end is already gone. Opening it works, and only the first write
// reports the loss ("The pipe is being closed").
type deadConn struct{ writes int }

func (d *deadConn) Read([]byte) (int, error) { return 0, io.EOF }
func (d *deadConn) Write(p []byte) (int, error) {
	d.writes++
	return 0, errors.New("The pipe is being closed.")
}
func (d *deadConn) Close() error { return nil }

// liveConn records requests and replays one canned response line.
type liveConn struct {
	wrote bytes.Buffer
	resp  *strings.Reader
}

func newLiveConn(response string) *liveConn {
	return &liveConn{resp: strings.NewReader(response + "\n")}
}

func (l *liveConn) Read(p []byte) (int, error)  { return l.resp.Read(p) }
func (l *liveConn) Write(p []byte) (int, error) { return l.wrote.Write(p) }
func (l *liveConn) Close() error                { return nil }

// halfDeadConn accepts the write and then loses the connection, so the request
// did reach the server. Retrying that would risk applying a click twice.
type halfDeadConn struct{ writes int }

func (h *halfDeadConn) Read([]byte) (int, error) { return 0, io.EOF }
func (h *halfDeadConn) Write(p []byte) (int, error) {
	h.writes++
	return len(p), nil
}
func (h *halfDeadConn) Close() error { return nil }

func TestCallReconnectsAfterDeadWrite(t *testing.T) {
	dead := &deadConn{}
	live := newLiveConn(`{"ok":true,"data":{"supported":true}}`)
	dials := 0
	c := &Client{conn: dead, reader: newScanner(dead), dial: func() (io.ReadWriteCloser, error) {
		dials++
		return live, nil
	}}

	supported, err := c.Click("btnSave")
	if err != nil {
		t.Fatalf("Click after a dead write: %v", err)
	}
	if !supported {
		t.Error("supported = false, want true")
	}
	if dials != 1 {
		t.Errorf("dials = %d, want exactly 1 reconnect", dials)
	}
	if got := live.wrote.String(); !strings.Contains(got, `"id":"btnSave"`) {
		t.Errorf("request did not reach the reconnected pipe; got %q", got)
	}
}

func TestCallDoesNotRetryAfterTheWriteLands(t *testing.T) {
	half := &halfDeadConn{}
	dials := 0
	c := &Client{conn: half, reader: newScanner(half), dial: func() (io.ReadWriteCloser, error) {
		dials++
		return newLiveConn(`{"ok":true,"data":{"supported":true}}`), nil
	}}

	if _, err := c.Click("btnSave"); err == nil {
		t.Fatal("Click succeeded, want an error when the response is lost")
	}
	if dials != 0 {
		t.Errorf("dials = %d, want 0: the request reached the server, so re-sending could double-click", dials)
	}
	if half.writes != 1 {
		t.Errorf("writes = %d, want 1", half.writes)
	}
}

func TestCallReportsOriginalErrorWhenReconnectFails(t *testing.T) {
	dead := &deadConn{}
	c := &Client{conn: dead, reader: newScanner(dead), dial: func() (io.ReadWriteCloser, error) {
		return nil, errors.New("pipe not available after 30s")
	}}

	_, err := c.Click("btnSave")
	if err == nil {
		t.Fatal("Click succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "The pipe is being closed") {
		t.Errorf("error lost the original write failure: %v", err)
	}
	if !strings.Contains(err.Error(), "reconnect failed") {
		t.Errorf("error does not mention the failed reconnect: %v", err)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	live := newLiveConn("")
	c := &Client{conn: live, reader: newScanner(live)}
	if err := c.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := c.Click("btnSave"); err == nil {
		t.Error("Click on a closed client succeeded, want an error")
	}
}
