// Package uihooks is a client for the UiHooks named-pipe NDJSON protocol
// (dotnet/UiHooks/README.md): a deterministic, in-process alternative to UI
// Automation for driving a running WPF/WinForms app that has embedded
// UiHookServer.StartIfEnabled. One request in flight at a time; the pipe
// itself supports exactly one connected client.
package uihooks

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// Node mirrors UiHooks' ElementSnapshot (PascalCase field names on the wire,
// matching the pipe protocol).
type Node struct {
	ID           string  `json:"Id"`
	IDUnique     bool    `json:"IsIdUnique,omitempty"`
	Path         string  `json:"Path,omitempty"`
	TypeName     string  `json:"TypeName"`
	Framework    string  `json:"Framework"`
	Role         string  `json:"Role,omitempty"`
	Region       string  `json:"Region,omitempty"`
	TemplatePart bool    `json:"IsTemplatePart,omitempty"`
	Value        *string `json:"Value"`
	IsEnabled    bool    `json:"IsEnabled"`
	IsVisible    bool    `json:"IsVisible"`
	IsSelected   *bool   `json:"IsSelected"`
	RowCount     *int    `json:"RowCount"`
	ColumnCount  *int    `json:"ColumnCount"`
	Children     []Node  `json:"Children"`

	// Label is Go-side enrichment, never sent by the live pipe (see
	// internal/core/crawl's AttachNearbyLabels): a best-effort caption for a
	// value-less input control, inferred from an adjacent WinForms/WPF Label
	// sibling — the closest thing to a form-field name most WinForms UIs
	// have, since they rarely wire up formal accessible-name association.
	Label *string `json:"label,omitempty"`
}

// ActionID returns the unambiguous live lookup key emitted by current
// UiHooks servers, falling back to Id for older saved crawls/servers.
func (n Node) ActionID() string {
	if n.IDUnique && n.ID != "" && !looksPositional(n.ID) {
		return n.ID
	}
	if n.Path != "" {
		return n.Path
	}
	return n.ID
}

func looksPositional(id string) bool {
	if len(id) < 3 || id[len(id)-1] != ']' {
		return false
	}
	open := len(id) - 2
	for open >= 0 && id[open] >= '0' && id[open] <= '9' {
		open--
	}
	return open >= 0 && id[open] == '[' && open < len(id)-2
}

// ListData is the full row/column payload for a list-like control, returned
// by Rows. Unlike Node's RowCount/ColumnCount, this materializes every
// cell's display text.
type ListData struct {
	Columns         []string   `json:"columns"`
	Rows            [][]string `json:"rows"`
	SelectedIndices []int      `json:"selectedIndices"`
}

// WindowInfo describes one currently open top-level window or form — both
// WPF Windows and WinForms Forms in the process, not just whichever one the
// host wired up as the default root (see the "windows" op in
// dotnet/UiHooks/README.md). ID is that window's HWND, hex-encoded, stable
// for its lifetime and safe to pass back to FocusWindow/CloseWindow.
type WindowInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	TypeName  string `json:"typeName"`
	Framework string `json:"framework"`
	IsMain    bool   `json:"isMain"`
}

// Client is a connection to a running UiHooks pipe server.
type Client struct {
	mu     sync.Mutex
	conn   io.ReadWriteCloser
	reader *bufio.Scanner
	// dial reopens the pipe after a dead connection is detected. Injected so
	// tests can exercise the reconnect path without a real named pipe.
	dial func() (io.ReadWriteCloser, error)
}

// newScanner wraps a connection in the response reader used for every call.
func newScanner(conn io.ReadWriteCloser) *bufio.Scanner {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024) // a full-tree snapshot can exceed the 64KB default token size
	return scanner
}

// Connect dials a UiHooks pipe by name (e.g. "VisualCasino.UiHooks" — not the
// full \\.\pipe\ path), retrying until timeout elapses. The pipe does not
// exist until the host app has constructed its root window and called
// StartIfEnabled — for the VisualCasino apps that's after the operator has
// logged in, so callers should expect to wait.
func Connect(pipeName string, timeout time.Duration) (*Client, error) {
	dial := func() (io.ReadWriteCloser, error) { return dialPipe(pipeName, timeout) }
	conn, err := dial()
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, reader: newScanner(conn), dial: dial}, nil
}

// Close closes the underlying pipe connection.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn = nil
	return err
}

// redial drops the current connection and opens a fresh one. Callers must hold
// c.mu. Only ever called after a failed write — see call.
func (c *Client) redial() error {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	if c.dial == nil {
		return errors.New("uihooks: connection is closed")
	}
	conn, err := c.dial()
	if err != nil {
		return err
	}
	c.conn = conn
	c.reader = newScanner(conn)
	return nil
}

type envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
}

func (c *Client) call(req map[string]any) (json.RawMessage, error) {
	line, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("uihooks: encode request: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return nil, errors.New("uihooks: connection is closed")
	}

	// A failed write means the request never reached the server, so re-sending
	// it cannot double-apply a click/set — reconnect and send once more. This
	// is the exact shape of a connection left dead by a host restart: the pipe
	// name still resolves and the connection still opens, and only the first
	// write reports the loss ("The pipe is being closed"). Read failures are
	// deliberately NOT retried: there the request did reach the server and may
	// already have taken effect.
	payload := append(line, '\n')
	if _, err := c.conn.Write(payload); err != nil {
		if rerr := c.redial(); rerr != nil {
			return nil, fmt.Errorf("uihooks: write request: %w (reconnect failed: %v)", err, rerr)
		}
		if _, rerr := c.conn.Write(payload); rerr != nil {
			return nil, fmt.Errorf("uihooks: write request after reconnect: %w", rerr)
		}
	}

	if !c.reader.Scan() {
		if err := c.reader.Err(); err != nil {
			return nil, fmt.Errorf("uihooks: read response: %w", err)
		}
		return nil, errors.New("uihooks: pipe closed by server")
	}

	var env envelope
	if err := json.Unmarshal(c.reader.Bytes(), &env); err != nil {
		return nil, fmt.Errorf("uihooks: decode response: %w", err)
	}
	if !env.OK {
		return nil, fmt.Errorf("uihooks: %s", env.Error)
	}
	return env.Data, nil
}

func decodeSupported(data json.RawMessage) (bool, error) {
	var payload struct {
		Supported bool `json:"supported"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return false, fmt.Errorf("uihooks: decode response: %w", err)
	}
	return payload.Supported, nil
}

// Snapshot walks the live tree from the host root, or from rootID's subtree
// when rootID is non-empty.
func (c *Client) Snapshot(rootID string) (Node, error) {
	req := map[string]any{"op": "snapshot", "rootId": nil}
	if rootID != "" {
		req["rootId"] = rootID
	}

	data, err := c.call(req)
	if err != nil {
		return Node{}, err
	}

	var node Node
	if err := json.Unmarshal(data, &node); err != nil {
		return Node{}, fmt.Errorf("uihooks: decode snapshot: %w", err)
	}
	return node, nil
}

// List returns every known element id in the current walk.
func (c *Client) List() ([]string, error) {
	data, err := c.call(map[string]any{"op": "list"})
	if err != nil {
		return nil, err
	}

	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil, fmt.Errorf("uihooks: decode list: %w", err)
	}
	return ids, nil
}

// Get reads id's current value. ok is false when the control has no value accessor.
func (c *Client) Get(id string) (value string, ok bool, err error) {
	data, err := c.call(map[string]any{"op": "get", "id": id})
	if err != nil {
		return "", false, err
	}

	var raw *string
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", false, fmt.Errorf("uihooks: decode get: %w", err)
	}
	if raw == nil {
		return "", false, nil
	}
	return *raw, true, nil
}

// Set writes id's value. supported is false when the control type has no setter.
func (c *Client) Set(id, value string) (supported bool, err error) {
	data, err := c.call(map[string]any{"op": "set", "id": id, "value": value})
	if err != nil {
		return false, err
	}
	return decodeSupported(data)
}

// Click invokes id. supported is false when the control type has no click handler.
func (c *Client) Click(id string) (supported bool, err error) {
	data, err := c.call(map[string]any{"op": "click", "id": id})
	if err != nil {
		return false, err
	}
	return decodeSupported(data)
}

// Options lists id's dropdown/list choices. supported is false when the
// control isn't a selector.
func (c *Client) Options(id string) (values []string, supported bool, err error) {
	data, err := c.call(map[string]any{"op": "options", "id": id})
	if err != nil {
		return nil, false, err
	}

	var payload struct {
		Supported bool     `json:"supported"`
		Values    []string `json:"values"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, false, fmt.Errorf("uihooks: decode options: %w", err)
	}
	return payload.Values, payload.Supported, nil
}

// Rows fetches full row/column data for a list-like control. supported is
// false when the control type has no row accessor.
func (c *Client) Rows(id string) (data ListData, supported bool, err error) {
	raw, err := c.call(map[string]any{"op": "rows", "id": id})
	if err != nil {
		return ListData{}, false, err
	}

	var payload struct {
		Supported       bool       `json:"supported"`
		Columns         []string   `json:"columns"`
		Rows            [][]string `json:"rows"`
		SelectedIndices []int      `json:"selectedIndices"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ListData{}, false, fmt.Errorf("uihooks: decode rows: %w", err)
	}
	return ListData{Columns: payload.Columns, Rows: payload.Rows, SelectedIndices: payload.SelectedIndices}, payload.Supported, nil
}

// SelectRows replaces id's row selection with exactly indices. supported is
// false when the control type has no row-selection setter.
func (c *Client) SelectRows(id string, indices []int) (supported bool, err error) {
	if indices == nil {
		indices = []int{}
	}
	data, err := c.call(map[string]any{"op": "select_rows", "id": id, "indices": indices})
	if err != nil {
		return false, err
	}
	return decodeSupported(data)
}

// Windows lists every currently open top-level window/form in the process —
// not just whichever one the host wired up as the default root.
func (c *Client) Windows() ([]WindowInfo, error) {
	data, err := c.call(map[string]any{"op": "windows"})
	if err != nil {
		return nil, err
	}

	var windows []WindowInfo
	if err := json.Unmarshal(data, &windows); err != nil {
		return nil, fmt.Errorf("uihooks: decode windows: %w", err)
	}
	return windows, nil
}

// FocusWindow retargets every subsequent op (snapshot/get/set/click/...) at
// the window with the given id (from Windows), until the next FocusWindow
// call. An empty id resets focus back to the host's default root.
func (c *Client) FocusWindow(id string) error {
	var req map[string]any
	if id == "" {
		req = map[string]any{"op": "focus_window", "window": nil}
	} else {
		req = map[string]any{"op": "focus_window", "window": id}
	}
	_, err := c.call(req)
	return err
}

// CloseWindow closes the window with the given id (from Windows) via its own
// Close(), not a raw WM_CLOSE. ok is false when no open window has that id.
func (c *Client) CloseWindow(id string) (ok bool, err error) {
	data, err := c.call(map[string]any{"op": "close_window", "window": id})
	if err != nil {
		return false, err
	}

	var payload struct {
		Closed bool `json:"closed"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return false, fmt.Errorf("uihooks: decode close_window: %w", err)
	}
	return payload.Closed, nil
}
