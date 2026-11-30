package clock

import (
	"context"
	"sort"
	"sync"
	"time"
)


type Clock interface {
	
	Now() time.Time
	
	Since(t time.Time) time.Duration
	
	After(d time.Duration) <-chan time.Time
	
	NewTimer(d time.Duration) Timer
	
	NewTicker(d time.Duration) Ticker
}


type Timer interface {
	C() <-chan time.Time
	
	Stop() bool
	
	
	Reset(d time.Duration) bool
}


type Ticker interface {
	C() <-chan time.Time
	Stop()
	Reset(d time.Duration)
}


type Real struct{}

func New() Clock { return Real{} }

func (Real) Now() time.Time { return time.Now() }

func (Real) Since(t time.Time) time.Duration { return time.Since(t) }

func (Real) After(d time.Duration) <-chan time.Time { return time.After(d) }

func (Real) NewTimer(d time.Duration) Timer { return realTimer{time.NewTimer(d)} }

func (Real) NewTicker(d time.Duration) Ticker { return realTicker{time.NewTicker(d)} }

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time        { return r.t.C }
func (r realTimer) Stop() bool                 { return r.t.Stop() }
func (r realTimer) Reset(d time.Duration) bool { return r.t.Reset(d) }

type realTicker struct{ t *time.Ticker }

func (r realTicker) C() <-chan time.Time   { return r.t.C }
func (r realTicker) Stop()                 { r.t.Stop() }
func (r realTicker) Reset(d time.Duration) { r.t.Reset(d) }


type Fake struct {
	mu      sync.Mutex
	now     time.Time
	waiters []*fakeWaiter
	
	
	changed chan struct{}
}

func NewFake(start time.Time) *Fake {
	return &Fake{now: start, changed: make(chan struct{})}
}

type fakeWaiter struct {
	when   time.Time
	period time.Duration
	active bool
	ch     chan time.Time
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}


func (f *Fake) Since(t time.Time) time.Duration { return f.Now().Sub(t) }

func (f *Fake) After(d time.Duration) <-chan time.Time { return f.NewTimer(d).C() }

func (f *Fake) NewTimer(d time.Duration) Timer {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := &fakeWaiter{ch: make(chan time.Time, 1)}
	f.schedule(w, d)
	return &fakeTimer{f: f, w: w}
}

func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("clock: non-positive interval for NewTicker")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w := &fakeWaiter{ch: make(chan time.Time, 1), period: d}
	f.schedule(w, d)
	return &fakeTicker{f: f, w: w}
}

func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.advanceTo(f.now.Add(d))
}


func (f *Fake) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t.Before(f.now) {
		f.now = t
		return
	}
	f.advanceTo(t)
}

func (f *Fake) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activeLocked()
}

func (f *Fake) BlockUntil(ctx context.Context, n int) error {
	for {
		f.mu.Lock()
		active := f.activeLocked()
		changed := f.changed
		f.mu.Unlock()

		if active >= n {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (f *Fake) schedule(w *fakeWaiter, d time.Duration) {
	w.when = f.now.Add(d)
	if !w.active {
		w.active = true
		f.waiters = append(f.waiters, w)
	}
	if d <= 0 && w.period == 0 {
		f.fire(w)
	}
	f.notifyLocked()
}

func (f *Fake) advanceTo(target time.Time) {
	for {
		next := f.nextDueLocked(target)
		if next == nil {
			break
		}
		f.now = next.when
		f.fire(next)
	}
	f.now = target
}

func (f *Fake) nextDueLocked(target time.Time) *fakeWaiter {
	sort.SliceStable(f.waiters, func(i, j int) bool {
		return f.waiters[i].when.Before(f.waiters[j].when)
	})
	for _, w := range f.waiters {
		if w.active && !w.when.After(target) {
			return w
		}
	}
	return nil
}

func (f *Fake) fire(w *fakeWaiter) {
	select {
		case w.ch <- f.now:
		default:
			}
				if w.period > 0 {
					w.when = w.when.Add(w.period)
					return
			}
	f.remove(w)
}

func (f *Fake) remove(w *fakeWaiter) bool {
	if !w.active {
		return false
	}
	w.active = false
	for i, x := range f.waiters {
		if x == w {
			f.waiters = append(f.waiters[:i], f.waiters[i+1:]...)
			break
		}
	}
	f.notifyLocked()
	return true
}

func (f *Fake) activeLocked() int { return len(f.waiters) }

func (f *Fake) notifyLocked() {
	close(f.changed)
	f.changed = make(chan struct{})
}

func drain(ch chan time.Time) {
	select {
	case <-ch:
	default:
	}
}

type fakeTimer struct {
	f *Fake
	w *fakeWaiter
}

func (t *fakeTimer) C() <-chan time.Time { return t.w.ch }

func (t *fakeTimer) Stop() bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	drain(t.w.ch)
	return t.f.remove(t.w)
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	wasActive := t.w.active
	drain(t.w.ch)
	t.f.schedule(t.w, d)
	return wasActive
}

type fakeTicker struct {
	f *Fake
	w *fakeWaiter
}

func (t *fakeTicker) C() <-chan time.Time { return t.w.ch }

func (t *fakeTicker) Stop() {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	drain(t.w.ch)
	t.f.remove(t.w)
}

func (t *fakeTicker) Reset(d time.Duration) {
	if d <= 0 {
		panic("clock: non-positive interval for Ticker.Reset")
	}
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	drain(t.w.ch)
	t.w.period = d
	t.f.schedule(t.w, d)
}


var (
	_ Clock = Real{}
	_ Clock = (*Fake)(nil)
)