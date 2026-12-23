package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"
)

func setWriteDeadline(controller *http.ResponseController, deadline time.Time) error {
	err := controller.SetWriteDeadline(deadline)
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	return err
}

// Keep delivery inside the configured timeout, but stop work early enough to
// send a 503. Expiring both at once can turn a timeout into EOF at the proxy.
func withDeliveryDeadline(parent context.Context, controller *http.ResponseController, deadline time.Time) (context.Context, context.CancelFunc, error) {
	if outer, ok := parent.Deadline(); ok && outer.Before(deadline) {
		deadline = outer
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return nil, nil, context.DeadlineExceeded
	}
	if err := setWriteDeadline(controller, deadline); err != nil {
		return nil, nil, err
	}
	reserve := min(time.Second, remaining/5)
	ctx, cancel := context.WithDeadline(parent, deadline.Add(-reserve))
	return ctx, cancel, nil
}

var statisticsDeliveryTimeout = 45 * time.Second

// Visitor catalog routes already hold an admission slot when they read their
// body. Bound that read so that a slow client cannot keep the slot.
const admittedBodyTimeout = 5 * time.Second

func decodeAdmittedJSON(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) bool {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(admittedBodyTimeout))
	if !decodeJSONWithLimit(w, r, destination, maxBytes) {
		return false
	}
	// net/http cancels the request when a read deadline expires, even once the
	// body is complete.
	_ = controller.SetReadDeadline(time.Time{})
	return true
}

// Keep heavy statistics reads inside proxy and server write timeouts so slow
// cold scans return a clean 503 while allowing the shared scan to finish.
func withStatisticsDeadline(w http.ResponseWriter, r *http.Request) (context.Context, context.CancelFunc, bool) {
	ctx, cancel, err := withDeliveryDeadline(r.Context(), http.NewResponseController(w), time.Now().Add(statisticsDeliveryTimeout))
	if err != nil {
		respondError(w, err)
		return nil, nil, false
	}
	return ctx, cancel, true
}

// Bound each write, including its flush. An idle HTTP/2 stream can be reset
// if the previous write deadline expires while waiting for the next update.
func writeStreamChunk(w http.ResponseWriter, payload []byte, timeout time.Duration) error {
	controller := http.NewResponseController(w)
	if err := setWriteDeadline(controller, time.Now().Add(timeout)); err != nil {
		return err
	}
	if payload == nil {
		w.WriteHeader(http.StatusOK)
	} else if _, err := w.Write(payload); err != nil {
		return err
	}
	if err := controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return setWriteDeadline(controller, time.Time{})
}
