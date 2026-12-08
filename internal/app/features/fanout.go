package features

import "sync"

// partPanics carries the panic of an answer's part read on a goroutine of
// its own back to the request's goroutine (ERR-008): left on the part's
// goroutine, outside the handler's recovery, a panic ends the process.
// National does the same for its parts.
type partPanics struct {
	mu       sync.Mutex
	panicked any
}

// do runs fn on a goroutine of wg, taking its panic.
func (p *partPanics) do(wg *sync.WaitGroup, fn func()) {
	wg.Go(func() {
		defer func() {
			if v := recover(); v != nil {
				p.mu.Lock()
				p.panicked = v
				p.mu.Unlock()
			}
		}()
		fn()
	})
}

// raise panics again, on the caller's goroutine, with a part's panic (the
// last taken, when several panicked); it is called once every part has
// ended (after wg.Wait).
func (p *partPanics) raise() {
	if p.panicked != nil {
		panic(p.panicked)
	}
}
