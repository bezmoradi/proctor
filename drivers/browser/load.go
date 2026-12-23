package browser

import (
	"context"
	"sync"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

type load struct {
	frame string
	done  chan struct{}

	mu        sync.Mutex
	loader    cdp.LoaderID
	first     bool
	requests  map[network.RequestID]cdp.LoaderID
	responses map[cdp.LoaderID]*network.Response
	failures  map[cdp.LoaderID]*network.EventLoadingFailed
	committed map[cdp.LoaderID]bool
	loaded    map[cdp.LoaderID]bool
	closed    bool
}

func (t *tab) navigateTo(ctx context.Context, target string) (*network.Response, error) {
	return t.load(ctx, false, func(ctx context.Context) (cdp.LoaderID, error) {
		res, err := chromedp.Call(ctx, page.Navigate, page.NavigateParams{URL: target})
		switch {
		case err != nil:
			return "", err
		case res.ErrorText != "":
			return "", &chromedp.LoadError{ErrorText: res.ErrorText}
		}
		return res.LoaderID, nil
	})
}

func (t *tab) reload(ctx context.Context) (*network.Response, error) {
	return t.load(ctx, true, func(ctx context.Context) (cdp.LoaderID, error) {
		_, err := chromedp.Call(ctx, page.Reload, page.ReloadParams{})
		return "", err
	})
}

func (t *tab) load(ctx context.Context, first bool, begin func(context.Context) (cdp.LoaderID, error)) (*network.Response, error) {
	l := &load{frame: string(t.target), done: make(chan struct{}), first: first, requests: map[network.RequestID]cdp.LoaderID{},
		responses: map[cdp.LoaderID]*network.Response{}, failures: map[cdp.LoaderID]*network.EventLoadingFailed{},
		committed: map[cdp.LoaderID]bool{}, loaded: map[cdp.LoaderID]bool{}}
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := chromedp.Listen(lctx, l.onEvent); err != nil {
		return nil, err
	}
	loader, err := begin(ctx)
	if err != nil {
		return nil, err
	}
	if !first {
		if loader == "" {
			return nil, nil
		}
		l.mu.Lock()
		l.loader = loader
		l.settle()
		l.mu.Unlock()
	}
	select {
	case <-l.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if f := l.failures[l.loader]; f != nil {
		return nil, &chromedp.LoadError{ErrorText: f.ErrorText}
	}
	return l.responses[l.loader], nil
}

func (l *load) onEvent(ev any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch ev := ev.(type) {
	case *network.EventRequestWillBeSent:
		if ev.Type != network.ResourceTypeDocument || string(ev.FrameID) != l.frame {
			return
		}
		l.requests[ev.RequestID] = ev.LoaderID
		if l.first && l.loader == "" {
			l.loader = ev.LoaderID
		}
	case *network.EventResponseReceived:
		if loader, ours := l.requests[ev.RequestID]; ours {
			l.responses[loader] = ev.Response
		}
	case *network.EventLoadingFailed:
		if loader, ours := l.requests[ev.RequestID]; ours {
			l.failures[loader] = ev
		}
	case *page.EventFrameNavigated:
		if ev.Frame != nil && string(ev.Frame.ID) == l.frame {
			l.committed[ev.Frame.LoaderID] = true
		}
	case *page.EventLoadEventFired:
		l.finish()
	case *page.EventFrameStoppedLoading:
		if string(ev.FrameID) == l.frame {
			l.finish()
		}
	}
	l.settle()
}

func (l *load) finish() {
	for loader := range l.committed {
		l.loaded[loader] = true
	}
}

func (l *load) settle() {
	if l.closed || l.loader == "" {
		return
	}
	f := l.failures[l.loader]
	if l.loaded[l.loader] || f != nil && f.Canceled {
		l.closed = true
		close(l.done)
	}
}
