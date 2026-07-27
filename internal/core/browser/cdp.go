package browser

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
)

type cdpDriver struct {
	allocCancel context.CancelFunc
	ctx         context.Context
	cancel      context.CancelFunc
}

// New launches a browser process and returns a ready Driver.
// For headed mode (default for UI testing) set cfg.Headless = false.
func New(cfg Config) (Driver, error) {
	// Start from the standard defaults then layer our overrides.
	opts := chromedp.DefaultExecAllocatorOptions[:]
	opts = append(opts,
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
	)
	if !cfg.Headless {
		// Override the headless flag included in DefaultExecAllocatorOptions.
		opts = append(opts, chromedp.Flag("headless", false))
	}
	if cfg.Executable != "" {
		opts = append(opts, chromedp.ExecPath(cfg.Executable))
	} else if strings.EqualFold(cfg.Type, "edge") {
		for _, p := range []string{
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		} {
			opts = append(opts, chromedp.ExecPath(p))
			break
		}
	}

	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(allocCtx)

	// Warm up: verify the browser process actually starts.
	tCtx, tCancel := context.WithTimeout(ctx, 20*time.Second)
	defer tCancel()
	if err := chromedp.Run(tCtx); err != nil {
		cancel()
		allocCancel()
		return nil, fmt.Errorf("browser failed to start: %w", err)
	}

	return &cdpDriver{allocCancel: allocCancel, ctx: ctx, cancel: cancel}, nil
}

// selOpts returns the CDP selector string and the chromedp query option.
// XPath uses BySearch (CDP performSearch); CSS uses the faster ByQuery.
func selOpts(s Selector) (string, chromedp.QueryOption) {
	if s.XPath != "" {
		return s.XPath, chromedp.BySearch
	}
	return s.CSS, chromedp.ByQuery
}

func (d *cdpDriver) Navigate(ctx context.Context, url string) error {
	// chromedp.Navigate waits for DOMContentLoaded. We additionally wait for
	// document.readyState == "complete" so scripts and images are settled.
	return chromedp.Run(d.ctx,
		chromedp.Navigate(url),
		chromedp.WaitReady("body", chromedp.ByQuery),
	)
}

func (d *cdpDriver) CurrentURL(ctx context.Context) (string, error) {
	var u string
	return u, chromedp.Run(d.ctx, chromedp.Location(&u))
}

func (d *cdpDriver) PageReady(ctx context.Context) (bool, error) {
	var state string
	err := chromedp.Run(d.ctx, chromedp.Evaluate(`document.readyState`, &state))
	return state == "complete", err
}

func (d *cdpDriver) Exists(ctx context.Context, s Selector) (bool, error) {
	var nodes []*cdp.Node
	sel := s.String()
	by := chromedp.ByQueryAll
	if s.XPath != "" {
		by = chromedp.BySearch
	}
	err := chromedp.Run(d.ctx, chromedp.Nodes(sel, &nodes, by, chromedp.AtLeast(0)))
	return len(nodes) > 0, err
}

func (d *cdpDriver) Text(ctx context.Context, s Selector) (string, error) {
	sel, by := selOpts(s)
	var text string
	err := chromedp.Run(d.ctx, chromedp.Text(sel, &text, by))
	return strings.TrimSpace(text), err
}

func (d *cdpDriver) Value(ctx context.Context, s Selector) (string, error) {
	sel, by := selOpts(s)
	var val string
	err := chromedp.Run(d.ctx, chromedp.Value(sel, &val, by))
	return val, err
}

func (d *cdpDriver) Attribute(ctx context.Context, s Selector, attr string) (string, error) {
	sel, by := selOpts(s)
	var val string
	var ok bool
	err := chromedp.Run(d.ctx, chromedp.AttributeValue(sel, attr, &val, &ok, by))
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("attribute %q not present on %q", attr, s.String())
	}
	return val, nil
}

func (d *cdpDriver) Click(ctx context.Context, s Selector) error {
	sel, by := selOpts(s)
	return chromedp.Run(d.ctx, chromedp.Click(sel, by))
}

func (d *cdpDriver) Fill(ctx context.Context, s Selector, text string) error {
	sel, by := selOpts(s)
	return chromedp.Run(d.ctx, chromedp.Clear(sel, by), chromedp.SendKeys(sel, text, by))
}

func (d *cdpDriver) Eval(ctx context.Context, script string) (string, error) {
	var res interface{}
	wrapped := fmt.Sprintf("(function(){ %s })()", script)
	err := chromedp.Run(d.ctx, chromedp.Evaluate(wrapped, &res))
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", nil
	}
	return fmt.Sprintf("%v", res), nil
}

func (d *cdpDriver) Close() {
	d.cancel()
	d.allocCancel()
}
