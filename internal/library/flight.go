package library

import (
	"context"
	"sync"
)

// flight runs at most one call per key at a time; callers asking for a key
// that is in flight wait for that call instead of starting another. Calls
// run in the background, so one caller giving up does not cancel the work
// others wait for.
type flight struct {
	mu    sync.Mutex
	calls map[string]*call
}

type call struct {
	done chan struct{}
	err  error
}

// do runs fn under key unless a call for key is already running, and waits
// for that call or for ctx. wg tracks the background work.
func (f *flight) do(ctx context.Context, wg *sync.WaitGroup, key string, fn func() error) error {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string]*call{}
	}
	c, ok := f.calls[key]
	if !ok {
		c = &call{done: make(chan struct{})}
		f.calls[key] = c
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.err = fn()
			f.mu.Lock()
			delete(f.calls, key)
			f.mu.Unlock()
			close(c.done)
		}()
	}
	f.mu.Unlock()
	select {
	case <-c.done:
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
