package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

func (s *server) notify(kind, id string) {
	if s.options.Jobs != nil {
		s.options.Jobs.Notify(kind, id)
	}
}

func (s *server) events(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache, no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		return
	}
	pool := s.sseStreams
	if pool == nil {
		pool = s.streams
	}
	select {
	case pool <- struct{}{}:
		defer func() { <-pool }()
	default:
		writeError(w, http.StatusServiceUnavailable, "Too many live update streams")
		return
	}
	controller := http.NewResponseController(w)
	notices, unsubscribe := s.options.Jobs.Subscribe()
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}
	if _, err := io.WriteString(w, "retry: 3000\n: connected\n\n"); err != nil {
		return
	}
	if err := controller.Flush(); err != nil {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	// Coalesce bursts of job/activity notifications into a single flush and
	// session check so rapid concurrent imports never multiply DB session reads.
	const coalesceWindow = 250 * time.Millisecond
	var flushTimer *time.Timer
	var flushC <-chan time.Time
	var pendingNotice any
	var pendingKind string
	hasPending := false
	stopFlush := func() {
		if flushTimer != nil {
			if !flushTimer.Stop() {
				select {
				case <-flushTimer.C:
				default:
				}
			}
			flushC = nil
		}
	}
	defer stopFlush()
	for {
		var message []byte
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, ok := s.auth.current(r); !ok {
				return
			}
			message = []byte(": heartbeat\n\n")
		case notice, ok := <-notices:
			if !ok {
				return
			}
			if !hasPending {
				pendingNotice = notice
				pendingKind = notice.Kind
				hasPending = true
				if flushTimer == nil {
					flushTimer = time.NewTimer(coalesceWindow)
				} else {
					flushTimer.Reset(coalesceWindow)
				}
				flushC = flushTimer.C
			} else if pendingKind != "" && notice.Kind != pendingKind {
				// Multiple distinct topics coalesced into one tick: clear kind
				// so clients fall back to a full live refresh without missing either.
				pendingKind = ""
				notice.Kind = ""
				notice.ID = ""
				pendingNotice = notice
			} else if pendingKind != "" {
				pendingNotice = notice
			}
			continue
		case <-flushC:
			flushC = nil
			hasPending = false
			pendingKind = ""
			if _, ok := s.auth.current(r); !ok {
				return
			}
			data, err := json.Marshal(pendingNotice)
			if err != nil {
				return
			}
			message = append(append([]byte("event: update\ndata: "), data...), '\n', '\n')
		}
		if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return
		}
		if _, err := w.Write(message); err != nil {
			return
		}
		if err := controller.Flush(); err != nil {
			return
		}
	}
}
