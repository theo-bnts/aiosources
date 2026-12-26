package aiosources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/buildinfo"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

const catalogAgent = "AIOSources/" + buildinfo.Release + " (+https://github.com/theo-bnts/aiosources)"

const progressPreserved = "Saved progress is preserved."

// catalogError is a game, software or music update failure that is safe to show.
// Its date is set only when the provider asked for a wait.
type catalogError struct {
	message string
	retryAt time.Time
}

func (e *catalogError) Error() string { return e.message }

// updateRetryDelay spaces the attempts of a failed information update, as the
// "Information retries" settings ask.
func (s *serviceRuntime) updateRetryDelay(ctx context.Context, attempt int) time.Duration {
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return syncRetryDelay(attempt)
	}
	return model.RetryBackoff(attempt-1, time.Duration(policy["sync_retry_seconds"])*time.Second, time.Duration(policy["sync_retry_max_seconds"])*time.Second)
}

// catalogFailure returns what a failed update leaves for the next one: a message,
// a date, and whether the provider asked for that date.
func (s *serviceRuntime) catalogFailure(ctx context.Context, subject, kept string, err error, attempt int) (string, time.Time, bool) {
	retryAt := time.Now().Add(s.updateRetryDelay(ctx, max(attempt, 1)))
	var known *catalogError
	switch {
	case errors.Is(err, context.Canceled):
		return subject + " information update interrupted. " + kept, retryAt, false
	case !errors.As(err, &known):
		return subject + " information update failed. " + kept, retryAt, false
	case known.retryAt.IsZero():
		return known.message, retryAt, false
	}
	return known.message, known.retryAt, true
}

// requestedWait reads the wait a provider asks for: a rate limit, or an outage
// that names its end. Other errors follow the retry settings.
func requestedWait(status int, retryAfter string, fallback time.Duration) (time.Duration, bool) {
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable && strings.TrimSpace(retryAfter) != "" {
		return metadataRetryAfter(retryAfter, fallback, time.Now()), true
	}
	return 0, false
}

func (s *serviceRuntime) catalogUnavailable(ctx context.Context, message string, status int, retryAfter string) *catalogError {
	failure := &catalogError{message: message}
	if wait, ok := requestedWait(status, retryAfter, s.updateRetryDelay(ctx, 1)); ok {
		failure.retryAt = time.Now().Add(wait)
	}
	return failure
}

type catalogRequest struct {
	client   *http.Client
	redirect func(*http.Request, []*http.Request) error
	// wait applies the provider's request rate, when it has one.
	wait     func(context.Context) error
	phase    string
	label    string
	endpoint string
	header   http.Header
	// kept says in failure messages what the next attempt starts from.
	kept string
	// archive downloads last as long as data keeps arriving.
	archive bool
}

// catalogResponse is an answer that is neither a rate limit nor a server error.
type catalogResponse struct {
	*http.Response
	label  string
	kept   string
	ctx    context.Context
	cancel context.CancelFunc
	body   io.Reader
}

func (r *catalogResponse) close() {
	if r.StatusCode == http.StatusOK {
		r.cancel()
		_ = r.Body.Close()
		return
	}
	drainAndClose(r.Body)
	r.cancel()
}

func (r *catalogResponse) etag() string { return strings.TrimSpace(r.Header.Get("ETag")) }

func (r *catalogResponse) rejected() error {
	return &catalogError{message: fmt.Sprintf("%s returned HTTP %d.", r.label, r.StatusCode)}
}

// readFailure explains why an archive could not be read to its end.
func (r *catalogResponse) readFailure(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.ctx.Err() != nil {
		return &catalogError{message: r.label + " timed out while downloading. " + r.kept}
	}
	return &catalogError{message: r.label + " could not be processed. " + r.kept}
}

// openCatalog sends a request again after a connection failure or a temporary
// provider error. A wait of more than a minute postpones the whole update.
func (s *serviceRuntime) openCatalog(ctx context.Context, h *operationHistory, q catalogRequest) (*catalogResponse, error) {
	timeout := "metadata_seconds"
	if q.archive {
		timeout = "inventory_seconds"
	}
	client, err := s.prepareOutgoingClient(ctx, q.client, timeout, true)
	if err != nil {
		return nil, err
	}
	if q.redirect != nil {
		client.CheckRedirect = q.redirect
	}
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return nil, err
	}
	headerTimeout := client.Timeout
	if q.archive {
		client.Timeout = 0
	}
	for attempt := 1; ; attempt++ {
		if q.wait != nil {
			if err = q.wait(ctx); err != nil {
				return nil, err
			}
		}
		// A timeout cancels its own attempt only, so the next one can still succeed.
		requestCtx, cancel := context.WithCancel(ctx)
		req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, q.endpoint, nil)
		if err != nil {
			cancel()
			return nil, outbound.ErrInvalidResponse
		}
		for name, values := range q.header {
			req.Header[name] = values
		}
		req.Header.Set("User-Agent", catalogAgent)
		var idle *time.Timer
		if q.archive {
			idle = time.AfterFunc(headerTimeout, cancel)
		}
		started, status := time.Now(), 0
		res, err := client.Do(req)
		if idle != nil {
			idle.Stop()
		}
		if res != nil {
			status = res.StatusCode
		}
		recordCatalogProviderCall(ctx, requestCtx, h, q.phase, status, started, err)
		if err == nil && status != http.StatusTooManyRequests && status < http.StatusInternalServerError {
			response := &catalogResponse{Response: res, label: q.label, kept: q.kept, ctx: requestCtx, cancel: cancel, body: res.Body}
			if q.archive {
				response.body = &archiveReader{reader: res.Body, timer: idle}
			}
			return response, nil
		}
		timedOut := requestCtx.Err() != nil
		wait := time.Duration(policy["request_retry_seconds"]*(1<<(attempt-1))) * time.Second
		retryAfter := ""
		if err == nil {
			retryAfter = res.Header.Get("Retry-After")
			wait = metadataRetryAfter(retryAfter, wait, time.Now())
			drainAndClose(res.Body)
		}
		cancel()
		if attempt >= policy["request_attempts"] || wait > time.Minute || ctx.Err() != nil {
			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case err == nil:
				return nil, s.catalogUnavailable(ctx, q.label+" is temporarily unavailable. "+q.kept, status, retryAfter)
			case timedOut:
				return nil, &catalogError{message: q.label + " timed out while connecting. " + q.kept}
			}
			return nil, &catalogError{message: q.label + " could not be reached. Check network settings."}
		}
		if err = outbound.Wait(ctx, wait); err != nil {
			return nil, err
		}
	}
}
