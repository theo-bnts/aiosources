package aiosources

import (
	"context"
	"sync"

	"github.com/theo-bnts/aiosources/internal/model"
)

type flight struct {
	warm           bool // Immutable admission state, shared by callers joining this check.
	automatic      bool
	backgroundSlot string // Capacity a background check gives up to a request, empty otherwise.
	done           chan struct{}
	err            error
	cancel         context.CancelFunc
	mu             sync.Mutex
	closed         bool
	watchers       map[chan model.AIOAvailability]struct{}
}

func (f *flight) subscribe() (<-chan model.AIOAvailability, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		ch := make(chan model.AIOAvailability)
		close(ch)
		return ch, func() {}
	}
	ch := make(chan model.AIOAvailability, 128)
	if f.watchers == nil {
		f.watchers = map[chan model.AIOAvailability]struct{}{}
	}
	f.watchers[ch] = struct{}{}
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			f.mu.Lock()
			if !f.closed {
				delete(f.watchers, ch)
			}
			f.mu.Unlock()
		})
	}
}

func (f *flight) hasWatchers() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.closed && len(f.watchers) > 0
}

func (f *flight) notify(item model.AIOAvailability) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || len(f.watchers) == 0 {
		return
	}
	for ch := range f.watchers {
		select {
		case ch <- item:
		default:
			// Slow consumer reconciles any missed observations from DB on finish.
		}
	}
}

func (f *flight) finish() {
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		for ch := range f.watchers {
			close(ch)
			delete(f.watchers, ch)
		}
	}
	f.mu.Unlock()
}
