package aiosources

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

const bookChangePageSize = 1000
const bookChangeMaxOffset = 10000
const bookChangeOverlap = 25
const bookChangePageStride = bookChangePageSize - bookChangeOverlap
const bookChangeMaxPages = 1 + (bookChangeMaxOffset+bookChangePageStride-1)/bookChangePageStride

var errBookContinuity = errors.New("Open Library change continuity could not be verified")
var errBookRequest = errors.New("Open Library information could not be retrieved")
var errBookDetailsBudget = errors.New("Open Library document processing exceeded its time limit without settling a record")

func (s *bookSync) SyncBooks(ctx context.Context, trigger string) (syncErr error) {
	if trigger != "manual" && trigger != "automatic" {
		return model.ErrInvalid
	}
	release, locked, err := s.DB.AIOLock(ctx, "openlibrary")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer release()
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if trigger == "automatic" {
		if !c.OpenLibraryEnabled {
			return nil
		}
		due, err := s.DB.Metadata.Books.OpenLibraryDue(ctx, c.OpenLibraryMinutes)
		if err != nil || !due {
			return err
		}
	}
	h, err := s.beginOperation(ctx, "metadata", "openlibrary", trigger, "", "openlibrary")
	if err != nil {
		return err
	}
	if err = s.DB.Metadata.Books.PrepareBookImport(ctx, c); err != nil {
		h.finish(ctx, err)
		return err
	}
	attempt := 0
	defer func() {
		h.finish(ctx, syncErr)
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if syncErr != nil {
			retryAt := time.Now().Add(s.bookSyncRetryDelay(final, max(attempt, 1)))
			var retry *bookRequestFailure
			if errors.As(syncErr, &retry) {
				retryAt = retry.retryAt
			}
			message := "Book information update failed. Saved progress is preserved; retry the update to continue."
			if errors.Is(syncErr, context.Canceled) {
				message = "Book information update interrupted. Saved progress is preserved."
			} else if retry != nil {
				message = "Open Library requested a waiting period. Saved progress is preserved."
			}
			_ = s.DB.Metadata.Books.FailOpenLibrary(final, message, retryAt)
		}
		_ = s.DB.Metadata.Books.RecordBookInformationActivity(final, syncErr, h.run.Processed, h.run.Errors)
	}()
	priorChanges, err := s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	if priorChanges.ProviderRetryAt != nil && priorChanges.ProviderRetryAt.After(time.Now()) {
		return &bookRequestFailure{retryAt: *priorChanges.ProviderRetryAt}
	}
	attempt, err = s.DB.Metadata.Books.BeginBookSync(ctx)
	if err != nil {
		return err
	}
	feedRetry := s.bookSyncRetryDelay(ctx, attempt)
	h.checkpoint(ctx, "book_changes")
	feedErr := s.collectBookTailIfDue(ctx, h, c.OpenLibraryMinutes, trigger == "manual", feedRetry)
	var retry *bookRequestFailure
	if errors.As(feedErr, &retry) {
		return feedErr
	}
	stop := s.keepBookTail(ctx, h, c.OpenLibraryMinutes, feedRetry)
	defer stop()
	state, err := s.DB.Metadata.Books.OpenLibraryStatus(ctx)
	if err != nil {
		return err
	}
	changes, err := s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	if !state.Complete || changes.NeedsDumpAfter != nil && (trigger == "manual" || changes.DumpCheckedAt == nil || time.Since(*changes.DumpCheckedAt) >= 24*time.Hour) {
		if err = s.syncBookExport(ctx, h); err != nil {
			return err
		}
		state, err = s.DB.Metadata.Books.OpenLibraryStatus(ctx)
		if err != nil {
			return err
		}
	}
	if state.SnapshotAt == nil {
		at, ok := books.ExportDate(state.Snapshot)
		if !ok {
			return errors.New("book export has no verifiable snapshot date; a new export is required")
		}
		if err = s.DB.Metadata.Books.SetBookSnapshotDate(ctx, at); err != nil {
			return err
		}
		state.SnapshotAt = &at
	}
	changes, err = s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	if changes.BootstrapDay == nil {
		if err = s.DB.Metadata.Books.BeginBookCatchup(ctx, *state.SnapshotAt); err != nil {
			return err
		}
	}
	if feedErr == nil && (changes.RetryAt == nil || !changes.RetryAt.After(time.Now())) {
		h.checkpoint(ctx, "book_changes")
		if err = s.catchUpBookDay(ctx, h); err != nil {
			return err
		}
	}
	if err = s.applyBookChanges(ctx, h); err != nil {
		return err
	}
	stop()
	changes, err = s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	if feedErr != nil && (changes.CheckedAt == nil || changes.Error != "" ||
		(priorChanges.CheckedAt != nil && !changes.CheckedAt.After(*priorChanges.CheckedAt))) {
		h.checkpoint(ctx, "book_changes")
		return feedErr
	}
	if changes.ProviderRetryAt != nil && changes.ProviderRetryAt.After(time.Now()) {
		return &bookRequestFailure{retryAt: *changes.ProviderRetryAt}
	}
	if changes.Error != "" {
		h.checkpoint(ctx, "book_changes")
		return errBookRequest
	}
	return s.DB.Metadata.Books.FinishBookChanges(ctx)
}

type bookRequestFailure struct{ retryAt time.Time }

func (s *bookSync) bookSyncRetryDelay(ctx context.Context, attempt int) time.Duration {
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return syncRetryDelay(attempt)
	}
	return model.RetryBackoff(attempt-1, time.Duration(policy["sync_retry_seconds"])*time.Second, time.Duration(policy["sync_retry_max_seconds"])*time.Second)
}

func (s *bookSync) bookProviderFailure(ctx context.Context, retryAfter string) error {
	delay := metadataRetryAfter(retryAfter, s.bookSyncRetryDelay(ctx, 1), time.Now())
	until := time.Now().Add(delay)
	s.bookRate.cooldown(delay)
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.DB.Metadata.Books.RetainBookProviderCooldown(final, until); err != nil {
		return err
	}
	return &bookRequestFailure{retryAt: until}
}

func (e *bookRequestFailure) Error() string {
	return "Open Library requested a retry; saved progress is preserved"
}

func (s *bookSync) bookGET(ctx context.Context, h *operationHistory, path, step string) ([]byte, int, string, error) {
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return nil, 0, "", err
	}
	for attempt := 0; ; attempt++ {
		body, status, location, err := s.bookGETOnce(ctx, h, path, step)
		if err == nil || !errors.Is(err, errBookRequest) || (status != 0 && status < 500) || attempt+1 >= policy["request_attempts"] {
			return body, status, location, err
		}
		if err := outbound.Wait(ctx, time.Duration(policy["request_retry_seconds"]*(1<<attempt))*time.Second); err != nil {
			return nil, status, "", err
		}
	}
}

func (s *bookSync) bookGETOnce(ctx context.Context, h *operationHistory, path, step string) ([]byte, int, string, error) {
	state, err := s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return nil, 0, "", err
	}
	if state.ProviderRetryAt != nil && state.ProviderRetryAt.After(time.Now()) {
		return nil, 0, "", &bookRequestFailure{retryAt: *state.ProviderRetryAt}
	}
	timeout, err := s.outgoingTimeout(ctx, "metadata_seconds")
	if err != nil {
		return nil, 0, "", err
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	base := s.BookAPIURL
	if base == "" {
		base = "https://openlibrary.org"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, 0, "", errBookRequest
	}
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, strings.TrimRight(base, "/")+path, nil)
	if err != nil {
		return nil, 0, "", errBookRequest
	}
	req.Header.Set("User-Agent", openLibraryAgent)
	req.Header.Set("Accept", "application/json")
	if err = s.bookRate.wait(requestCtx); err != nil {
		if ctx.Err() != nil {
			return nil, 0, "", ctx.Err()
		}
		return nil, 0, "", errBookRequest
	}
	client := s.BookHTTP
	if client == nil {
		client = &http.Client{Transport: s.Network.Transport("metadata:openlibrary", outbound.HTTPTransport())}
		defer client.CloseIdleConnections()
	}
	copyClient, err := s.prepareOutgoingClient(ctx, client, "metadata_seconds", true)
	if err != nil {
		return nil, 0, "", err
	}
	started := time.Now()
	response, err := copyClient.Do(req)
	status := 0
	if response != nil {
		status = response.StatusCode
	}
	defer func() { recordCatalogProviderCall(ctx, requestCtx, h, step, status, started, err) }()
	if err != nil {
		if ctx.Err() != nil {
			return nil, status, "", ctx.Err()
		}
		return nil, status, "", errBookRequest
	}
	defer drainAndClose(response.Body)
	if status == 429 || status == 503 && strings.TrimSpace(response.Header.Get("Retry-After")) != "" {
		return nil, status, "", s.bookProviderFailure(ctx, response.Header.Get("Retry-After"))
	}
	if status == http.StatusNotFound || status >= 300 && status < 400 {
		return nil, status, response.Header.Get("Location"), nil
	}
	if status != 200 {
		return nil, status, "", errBookRequest
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if len(body) > 8<<20 {
		err = outbound.ErrInvalidResponse
	}
	if err != nil {
		return nil, status, "", errBookRequest
	}
	return body, status, "", nil
}

func (s *bookSync) bookChangePage(ctx context.Context, h *operationHistory, path string, offset int) ([]books.Change, error) {
	query := path + "?limit=" + strconv.Itoa(bookChangePageSize)
	if offset > 0 {
		query += "&offset=" + strconv.Itoa(offset)
	}
	body, status, _, err := s.bookGET(ctx, h, query, "book_changes")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errBookRequest
	}
	return books.DecodeChanges(body, time.Now().UTC())
}

func (s *bookSync) queueBookPage(ctx context.Context, page []books.Change) error {
	byID := map[string]books.ChangeKey{}
	for _, change := range page {
		for _, key := range change.Keys {
			if prior, exists := byID[key.ID]; !exists || key.Revision > prior.Revision {
				byID[key.ID] = key
			}
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for start := 0; start < len(ids); start += 250 {
		batch := make([]books.ChangeKey, 0, 250)
		for _, id := range ids[start:min(start+250, len(ids))] {
			batch = append(batch, byID[id])
		}
		if err := s.DB.Metadata.Books.QueueBookChanges(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}

func bookPageOverlaps(previous, next []books.Change) bool {
	if len(previous) == 0 {
		return true
	}
	seen := map[string]bool{}
	for _, row := range next {
		seen[row.ID] = true
	}
	for _, row := range previous[max(0, len(previous)-bookChangeOverlap):] {
		if !seen[row.ID] {
			return false
		}
	}
	// A server ignoring offsets must not make repeated pages look like progress.
	return len(next) < bookChangePageSize || next[len(next)-1].ID != previous[len(previous)-1].ID
}

// A head is acknowledged only after every page leading back to the saved
// anchor has been validated and all its document jobs have committed.
func (s *bookSync) collectBookTail(ctx context.Context, h *operationHistory) error {
	state, err := s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	page, err := s.bookChangePage(ctx, h, "/recentchanges.json", 0)
	if err != nil {
		return err
	}
	if len(page) == 0 {
		return errBookContinuity
	}
	head := page[0]
	if state.AnchorAt != nil && head.At.Before(*state.AnchorAt) {
		return errBookContinuity
	}
	if state.AnchorID == "" {
		if err = s.queueBookPage(ctx, page); err != nil {
			return err
		}
		return s.DB.Metadata.Books.AdvanceBookAnchor(ctx, "", head)
	}
	reached, err := s.queueBookTailPage(ctx, state, page)
	if err != nil {
		return err
	}
	if !reached {
		// A short global page can also omit the saved anchor. The last
		// global event ties the dated scan to the global feed.
		reached, err = s.collectBookTailDays(ctx, h, state, page[len(page)-1])
		if err != nil {
			return err
		}
	}
	if !reached {
		return s.DB.Metadata.Books.RestartBookAnchor(ctx, state.AnchorID, head)
	}
	return s.DB.Metadata.Books.AdvanceBookAnchor(ctx, state.AnchorID, head)
}

func (s *bookSync) queueBookTailPage(ctx context.Context, state store.BookChangesState, page []books.Change) (bool, error) {
	for i, row := range page {
		if row.ID == state.AnchorID {
			if state.AnchorAt == nil || !row.At.Equal(*state.AnchorAt) {
				return false, errBookContinuity
			}
			return true, s.queueBookPage(ctx, page[:i])
		}
	}
	return false, s.queueBookPage(ctx, page)
}

func (s *bookSync) collectBookTailDays(ctx context.Context, h *operationHistory, state store.BookChangesState, covered books.Change) (bool, error) {
	if state.AnchorAt == nil {
		return false, errBookContinuity
	}
	anchorDay := state.AnchorAt.UTC().Truncate(24 * time.Hour)
	coveredDay := covered.At.UTC().Truncate(24 * time.Hour)
	coveredFound, reached := false, false
	pagesLeft := bookChangeMaxPages
	for day := coveredDay; !day.Before(anchorDay); day = day.AddDate(0, 0, -1) {
		complete, err := s.walkBookChangeDay(ctx, h, day, func(page []books.Change) (bool, error) {
			pagesLeft--
			if !coveredFound {
				for _, row := range page {
					if row.ID != covered.ID {
						continue
					}
					if !row.At.Equal(covered.At) {
						return false, errBookContinuity
					}
					coveredFound = true
					break
				}
			}
			if day.Equal(coveredDay) {
				// Keep ties at the boundary, since the two feeds may order
				// equal timestamps differently.
				start := sort.Search(len(page), func(i int) bool { return !page[i].At.After(covered.At) })
				page = page[start:]
			}
			var err error
			reached, err = s.queueBookTailPage(ctx, state, page)
			return reached || pagesLeft == 0, err
		})
		if err != nil {
			return false, err
		}
		if reached || !complete || !coveredFound || pagesLeft == 0 {
			return reached && coveredFound, nil
		}
	}
	return false, nil
}

func (s *bookSync) collectBookTailIfDue(ctx context.Context, h *operationHistory, minutes int, force bool, delay time.Duration) error {
	state, err := s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	if !force && state.RetryAt != nil && state.RetryAt.After(now) {
		return nil
	}
	if !force && state.CheckedAt != nil && state.CheckedAt.Add(time.Duration(minutes)*time.Minute).After(now) {
		return nil
	}
	if err = s.collectBookTail(ctx, h); err != nil {
		retryAt := time.Now().Add(delay)
		var retry *bookRequestFailure
		if errors.As(err, &retry) {
			retryAt = retry.retryAt
		}
		if ctx.Err() == nil {
			_ = s.DB.Metadata.Books.BookFeedFailed(ctx, retryAt)
		}
	}
	return err
}

// Collect while the large gzip stream or a backlog is being processed. The
// collector stores only compact jobs and never mutates the bibliographic data.
func (s *bookSync) keepBookTail(ctx context.Context, h *operationHistory, minutes int, retry time.Duration) func() {
	life, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-ticker.C:
				_ = s.collectBookTailIfDue(life, h, minutes, false, retry)
			}
		}
	}()
	return func() { cancel(); group.Wait() }
}

// Historical days bridge the published snapshot and the beginning of the
// continuous tail. Reaching a provider cap is a gap, never a successful sync.
func (s *bookSync) catchUpBookDay(ctx context.Context, h *operationHistory) error {
	state, err := s.DB.Metadata.Books.BookChangesState(ctx)
	if err != nil {
		return err
	}
	if state.BootstrapComplete || state.NeedsDumpAfter != nil {
		return nil
	}
	if state.BootstrapDay == nil || state.TailSince == nil {
		return errBookContinuity
	}
	day := state.BootstrapDay.UTC()
	needsBoundary := day.Format("2006-01-02") == state.TailSince.UTC().Format("2006-01-02")
	foundBoundary := false
	complete, err := s.walkBookChangeDay(ctx, h, day, func(page []books.Change) (bool, error) {
		for _, change := range page {
			if change.ID == state.TailID && change.At.Equal(*state.TailSince) {
				foundBoundary = true
			}
		}
		return false, s.queueBookPage(ctx, page)
	})
	if err != nil {
		return err
	}
	if !complete || (needsBoundary && !foundBoundary) {
		return s.DB.Metadata.Books.RequireBookExport(ctx, *state.TailSince)
	}
	return s.DB.Metadata.Books.AdvanceBookCatchup(ctx, day, day.AddDate(0, 0, 1))
}

// Walk a UTC day until the visitor finds its boundary or the provider
// reaches the end. A repeated page or the offset cap leaves coverage unproven.
func (s *bookSync) walkBookChangeDay(ctx context.Context, h *operationHistory, day time.Time, visit func([]books.Change) (bool, error)) (bool, error) {
	path := "/recentchanges/" + day.Format("2006/01/02") + ".json"
	nextDay := day.AddDate(0, 0, 1)
	var previous []books.Change
	for offset := 0; ; {
		page, err := s.bookChangePage(ctx, h, path, offset)
		if err != nil {
			return false, err
		}
		if !bookPageOverlaps(previous, page) {
			return false, nil
		}
		for _, change := range page {
			if change.At.Before(day) || !change.At.Before(nextDay) {
				return false, books.ErrChanges
			}
		}
		stop, err := visit(page)
		if err != nil {
			return false, err
		}
		if stop || len(page) < bookChangePageSize {
			return true, nil
		}
		if offset == bookChangeMaxOffset {
			return false, nil
		}
		previous = page
		offset = min(offset+bookChangePageStride, bookChangeMaxOffset)
	}
}

func (s *bookSync) readBookDocument(ctx context.Context, h *operationHistory, job store.BookChangeJob) (books.Record, error) {
	docPath := books.Path(job.ID)
	if docPath == "" {
		return books.Record{}, books.ErrChanges
	}
	body, status, location, err := s.bookGET(ctx, h, docPath+".json", "book_details")
	if err != nil {
		return books.Record{}, err
	}
	if status == 404 {
		if job.Attempts < 1 || time.Since(job.ChangedAt) < 2*time.Minute {
			return books.Record{}, errBookRequest
		}
		return books.Record{Deleted: job.ID, Revision: job.Revision, Modified: &job.ChangedAt}, nil
	}
	if status >= 300 && status < 400 {
		base := s.BookAPIURL
		if base == "" {
			base = "https://openlibrary.org"
		}
		origin, e := url.Parse(base)
		if e != nil || origin.Host == "" {
			return books.Record{}, books.ErrChanges
		}
		target, e := origin.Parse(location)
		if e != nil || target.User != nil || target.Fragment != "" || target.Host != origin.Host || target.Scheme != origin.Scheme {
			return books.Record{}, books.ErrChanges
		}
		key := books.Key(strings.TrimSuffix(target.Path, ".json"))
		if key == "" || key == job.ID || books.Path(key) != strings.TrimSuffix(target.Path, ".json") {
			return books.Record{}, books.ErrChanges
		}
		return books.Record{Redirect: &books.Redirect{Source: job.ID, Target: key}, Revision: job.Revision, Modified: &job.ChangedAt}, nil
	}
	if status != 200 {
		return books.Record{}, errBookRequest
	}
	return books.DecodeDocument(job.ID, job.Revision, body)
}

// Grouped reads reduce requests without depending on the legacy endpoint for
// correctness. Unsupported envelopes fall back to individual document reads.
func (s *bookSync) readBookDocuments(ctx context.Context, h *operationHistory, jobs []store.BookChangeJob) (map[string]books.Record, bool, error) {
	keys := make([]string, 0, len(jobs))
	revisions := make(map[string]int64, len(jobs))
	for _, job := range jobs {
		docPath := books.Path(job.ID)
		if docPath == "" {
			return nil, false, books.ErrChanges
		}
		keys = append(keys, docPath)
		revisions[job.ID] = job.Revision
	}
	query, err := json.Marshal(keys)
	if err != nil {
		return nil, true, err
	}
	body, status, _, err := s.bookGET(ctx, h, "/api/get_many?keys="+url.QueryEscape(string(query)), "book_details")
	if status == http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusMethodNotAllowed || status == http.StatusGone {
		return nil, false, nil
	}
	if err != nil {
		if errors.Is(err, errBookRequest) && status == http.StatusOK {
			return nil, false, nil
		}
		return nil, true, err
	}
	if status != http.StatusOK {
		return nil, false, nil
	}
	records, err := books.DecodeDocuments(body, revisions)
	if err != nil {
		return nil, false, nil
	}
	return records, true, nil
}

func (s *bookSync) applyBookChanges(ctx context.Context, h *operationHistory) (applyErr error) {
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	settled := false
	defer func() {
		// A bounded pass can yield after settling jobs. Hitting the limit
		// repeatedly on the first job requires a diagnostic and backoff.
		if ctx.Err() == nil && work.Err() == context.DeadlineExceeded && (applyErr == nil || errors.Is(applyErr, context.DeadlineExceeded)) {
			applyErr = nil
			if !settled {
				applyErr = errBookDetailsBudget
			}
		}
	}()
	failures := 0
	batchNumber := 0
	groupedReads := true
	lastHistory := time.Now()
	for work.Err() == nil {
		var jobs []store.BookChangeJob
		var err error
		batchNumber++
		if batchNumber%3 == 0 {
			jobs, err = s.DB.Metadata.Books.OldestBookChangeJobs(work, 25)
		} else {
			jobs, err = s.DB.Metadata.Books.BookChangeJobs(work, 25)
		}
		if work.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			return nil
		}
		if h.run.Phase != "book_details" {
			h.checkpoint(ctx, "book_details")
		}
		pending := jobs[:0]
		for _, job := range jobs {
			known, err := s.DB.Metadata.Books.AcknowledgeKnownBookChange(work, job)
			if work.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return err
			}
			if !known {
				pending = append(pending, job)
			} else {
				settled = true
			}
		}
		var records map[string]books.Record
		if groupedReads && len(pending) > 1 {
			records, groupedReads, err = s.readBookDocuments(work, h, pending)
			if work.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return err
			}
		}
		for _, job := range pending {
			if work.Err() != nil {
				return ctx.Err()
			}
			record, exists := records[job.ID]
			var err error
			if !exists {
				record, err = s.readBookDocument(work, h, job)
			}
			if work.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				var retry *bookRequestFailure
				if errors.As(err, &retry) {
					return err
				}
				delay := model.RetryBackoff(job.Attempts, time.Duration(policy["detail_retry_seconds"])*time.Second, time.Duration(policy["detail_retry_max_seconds"])*time.Second)
				if e := s.DB.Metadata.Books.DeferBookChange(ctx, job, delay); e != nil {
					return e
				}
				settled = true
				h.run.Errors++
				failures++
				if failures >= 3 {
					return err
				}
				continue
			}
			relevant, err := s.DB.Metadata.Books.BookChangeRelevant(work, record)
			if err != nil {
				return err
			}
			if !relevant {
				if err = s.DB.Metadata.Books.ExcludeBookChange(work, job, record); err != nil {
					return err
				}
				settled = true
				h.run.Processed++
				failures = 0
				s.queueAutomaticMatching(ctx)
				if time.Since(lastHistory) >= 5*time.Second {
					h.checkpoint(ctx, "book_details")
					lastHistory = time.Now()
				}
				continue
			}
			dependencies, err := s.DB.Metadata.Books.BookDependencies(work, record)
			if err != nil {
				return err
			}
			keys := make([]books.ChangeKey, 0, len(dependencies))
			for _, id := range dependencies {
				keys = append(keys, books.ChangeKey{ID: id, At: job.ChangedAt})
			}
			if len(keys) > 0 {
				if err = s.DB.Metadata.Books.QueueBookDependencies(work, keys); err != nil {
					return err
				}
			}
			if err = s.DB.Metadata.Books.ApplyBookChange(work, job, record); err != nil {
				return err
			}
			settled = true
			h.run.Processed++
			s.queueAutomaticMatching(ctx)
			failures = 0
			if time.Since(lastHistory) >= 5*time.Second {
				h.checkpoint(ctx, "book_details")
				lastHistory = time.Now()
			}
		}
	}
	return ctx.Err()
}
