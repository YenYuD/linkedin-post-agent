package card

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

var ErrUnavailable = errors.New("card renderer unavailable")

const (
	Size          = 1200
	renderTimeout = 20 * time.Second
	maxParallel   = 2
)

// Renderer screenshots cards with one shared headless Chrome, started on first use.
type Renderer struct {
	execPath string
	sem      chan struct{}

	mu      sync.Mutex
	browser context.Context
	cancel  func()
}

func NewRenderer(execPath string) *Renderer {
	return &Renderer{execPath: execPath, sem: make(chan struct{}, maxParallel)}
}

func (r *Renderer) start() (context.Context, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.browser != nil && r.browser.Err() == nil {
		return r.browser, nil
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.NoSandbox, chromedp.DisableGPU, chromedp.Flag("hide-scrollbars", true))
	if r.execPath != "" {
		opts = append(opts, chromedp.ExecPath(r.execPath))
	}
	actx, acancel := chromedp.NewExecAllocator(context.Background(), opts...)
	bctx, bcancel := chromedp.NewContext(actx)
	if err := chromedp.Do(bctx); err != nil {
		bcancel()
		acancel()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	r.browser, r.cancel = bctx, func() { bcancel(); acancel() }
	return bctx, nil
}

// Render returns the card as a Size×Size PNG.
func (r *Renderer) Render(ctx context.Context, c Card) ([]byte, error) {
	html, err := HTML(c)
	if err != nil {
		return nil, err
	}
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	browser, err := r.start()
	if err != nil {
		return nil, err
	}
	tab, cancelTab := chromedp.NewContext(browser)
	defer cancelTab()
	tab, cancelT := context.WithTimeout(tab, renderTimeout)
	defer cancelT()
	stop := context.AfterFunc(ctx, cancelT)
	defer stop()

	err = chromedp.Do(tab,
		chromedp.EmulateViewport(Size, Size),
		chromedp.Navigate("about:blank"),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			tree, err := cdp.Call(ctx, t, page.GetFrameTree, cdp.Empty{})
			if err != nil {
				return err
			}
			_, err = cdp.Call(ctx, t, page.SetDocumentContent,
				page.SetDocumentContentParams{FrameID: tree.FrameTree.Frame.ID, HTML: string(html)})
			return err
		}),
	)
	if err == nil {
		_, err = chromedp.Run(tab, chromedp.Evaluate[bool](`document.fonts.ready.then(() => true)`, chromedp.EvalAwaitPromise))
	}
	var png []byte
	if err == nil {
		png, err = chromedp.Run(tab, chromedp.CaptureScreenshot())
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return png, nil
}

func (r *Renderer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
		r.browser, r.cancel = nil, nil
	}
}
