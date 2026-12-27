// Package clock provides real and deterministic clocks for collection and tests.
package clock

import (
	"sync"
	"time"
)

// Clock is the small portion of timekeeping needed by the application.
type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}

// Ticker is a stoppable ticker with a receive-only channel.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

// Real uses the operating system clock.
type Real struct{}

// NewReal returns an operating-system clock.
func NewReal() *Real { return &Real{} }

// Now returns the current wall time.
func (*Real) Now() time.Time { return time.Now() }

// NewTicker returns a real time ticker.
func (*Real) NewTicker(interval time.Duration) Ticker {
	return &realTicker{ticker: time.NewTicker(interval)}
}

type realTicker struct {
	ticker *time.Ticker
}

func (t *realTicker) C() <-chan time.Time { return t.ticker.C }
func (t *realTicker) Stop()               { t.ticker.Stop() }

// Manual is a deterministic clock. Advance moves time and notifies tickers.
// Ticker notifications are coalesced if a consumer has not caught up.
type Manual struct {
	mu      sync.Mutex
	now     time.Time
	nextID  uint64
	tickers map[uint64]*manualTicker
}

// NewManual returns a manual clock starting at start.
func NewManual(start time.Time) *Manual {
	return &Manual{now: start.UTC(), tickers: make(map[uint64]*manualTicker)}
}

// Now returns the manually controlled time.
func (m *Manual) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

// Advance moves the manual clock forward and returns the new time.
func (m *Manual) Advance(interval time.Duration) time.Time {
	if interval < 0 {
		panic("clock: cannot advance backwards")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = m.now.Add(interval)
	for _, ticker := range m.tickers {
		if m.now.Before(ticker.next) {
			continue
		}
		select {
		case ticker.ch <- m.now:
		default:
		}
		// Coalesce missed ticks while preserving the next future deadline.
		for !m.now.Before(ticker.next) {
			ticker.next = ticker.next.Add(ticker.interval)
		}
	}
	return m.now
}

// NewTicker registers a deterministic ticker.
func (m *Manual) NewTicker(interval time.Duration) Ticker {
	if interval <= 0 {
		panic("clock: ticker interval must be positive")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	ticker := &manualTicker{
		clock:    m,
		id:       m.nextID,
		interval: interval,
		next:     m.now.Add(interval),
		ch:       make(chan time.Time, 1),
	}
	m.tickers[ticker.id] = ticker
	return ticker
}

type manualTicker struct {
	clock    *Manual
	id       uint64
	interval time.Duration
	next     time.Time
	ch       chan time.Time
	stopped  bool
}

func (t *manualTicker) C() <-chan time.Time { return t.ch }

func (t *manualTicker) Stop() {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	if t.stopped {
		return
	}
	t.stopped = true
	delete(t.clock.tickers, t.id)
}
