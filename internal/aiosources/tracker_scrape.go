package aiosources

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/trackers"
)

func (s *trackerService) acquireSeederSlot(ctx context.Context) bool {
	if s.seederSem == nil {
		return true
	}
	select {
	case s.seederSem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *trackerService) releaseSeederSlot() {
	if s.seederSem != nil {
		<-s.seederSem
	}
}

func (s *trackerService) scrapeSeederGroup(
	ctx context.Context,
	g *seederScrapeGroup,
	persistPrivateDB bool,
	generation int64,
	knownTTL time.Duration,
	emit func(map[string]model.CatalogSeeders),
) {
	// Deduplicate hashes already being scraped concurrently for this same scope.
	toScrape := make([]string, 0, len(g.hashes))
	ownWaiters := map[string]*seederWaiter{}
	existingWaiters := map[string]*seederWaiter{}

	s.seederFlightsMu.Lock()
	if s.seederFlights == nil {
		s.seederFlights = map[string]*seederWaiter{}
	}
	for _, hash := range g.hashes {
		key := g.scope + "\x00" + hash
		if w, active := s.seederFlights[key]; active {
			existingWaiters[hash] = w
		} else {
			w := &seederWaiter{done: make(chan struct{}), result: model.CatalogSeeders{State: "unknown"}}
			s.seederFlights[key] = w
			ownWaiters[hash] = w
			toScrape = append(toScrape, hash)
		}
	}
	s.seederFlightsMu.Unlock()

	var waiterWg sync.WaitGroup
	if len(existingWaiters) > 0 {
		waiterWg.Add(1)
		go func() {
			defer waiterWg.Done()
			batch := make(map[string]model.CatalogSeeders, len(existingWaiters))
			resumed := *g
			resumed.hashes = nil
			for hash, w := range existingWaiters {
				select {
				case <-w.done:
					if w.interrupted && ctx.Err() == nil {
						resumed.hashes = append(resumed.hashes, hash)
						continue
					}
					batch[hash] = w.result
				case <-ctx.Done():
					batch[hash] = model.CatalogSeeders{State: "unknown"}
				}
			}
			emit(batch)
			if len(resumed.hashes) > 0 {
				s.scrapeSeederGroup(ctx, &resumed, persistPrivateDB, generation, knownTTL, emit)
			}
		}()
	}

	completeHashes := func(results map[string]model.CatalogSeeders) {
		if len(results) == 0 {
			return
		}
		s.seederFlightsMu.Lock()
		for hash, res := range results {
			if w, ok := ownWaiters[hash]; ok {
				w.result = res
				w.interrupted = res.State != "known" && ctx.Err() != nil
				delete(ownWaiters, hash)
				delete(s.seederFlights, g.scope+"\x00"+hash)
				close(w.done)
			}
		}
		s.seederFlightsMu.Unlock()
	}

	defer func() {
		if len(ownWaiters) == 0 {
			return
		}
		s.seederFlightsMu.Lock()
		for hash, w := range ownWaiters {
			w.interrupted = ctx.Err() != nil
			delete(s.seederFlights, g.scope+"\x00"+hash)
			close(w.done)
		}
		clear(ownWaiters)
		s.seederFlightsMu.Unlock()
	}()

	if len(toScrape) > 0 {
		persistAndEmit := func(chunkResults map[string]model.CatalogSeeders, shouldPersist bool) {
			completeHashes(chunkResults)
			if shouldPersist && len(chunkResults) > 0 {
				now := time.Now()
				if g.public || persistPrivateDB {
					dbItems := make([]model.TrackerSeeder, 0, len(chunkResults))
					for hash, st := range chunkResults {
						var seeders, leechers *int
						if st.State == "known" && st.Seeders != nil {
							seeders = cloneIntPtr(st.Seeders)
							leechers = cloneIntPtr(st.Leechers)
						}
						dbItems = append(dbItems, model.TrackerSeeder{
							Generation: generation,
							Scope:      g.scope,
							Hash:       hash,
							Seeders:    seeders,
							Leechers:   leechers,
							CheckedAt:  now,
						})
					}
					baseCtx := s.ctx
					if baseCtx == nil {
						baseCtx = context.Background()
					}
					saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(baseCtx), 5*time.Second)
					_ = s.DB.Availability.SaveTrackerSeedersBatch(saveCtx, dbItems)
					cancelSave()
				} else {
					s.putVisitorSeeders(g.scope, chunkResults, generation, now, knownTTL)
				}
			}
			emit(chunkResults)
		}

		if g.public {
			s.scrapePublicHashes(ctx, toScrape, persistAndEmit)
		} else {
			s.scrapePrivateHashes(ctx, g.scope, g.provider, g.announce, toScrape, persistAndEmit)
		}
	}

	waiterWg.Wait()
}

func (s *trackerService) scrapePublicHashes(
	ctx context.Context,
	hashes []string,
	onChunk func(map[string]model.CatalogSeeders, bool),
) {
	endpoints := s.publicTrackers()
	if len(endpoints) == 0 {
		unknown := make(map[string]model.CatalogSeeders, len(hashes))
		for _, h := range hashes {
			unknown[h] = model.CatalogSeeders{State: "unknown"}
		}
		onChunk(unknown, false)
		return
	}

	client := s.TrackerHTTP
	if client == nil {
		client = trackers.NewHTTPClient(s.Network, s.trackerIPAllowed)
	}
	target := "source:public-trackers"

	var chunkWg sync.WaitGroup
	// Allow up to 2 chunks of 40 hashes concurrently per public group.
	chunkGate := make(chan struct{}, 2)

chunkLoop:
	for start := 0; start < len(hashes); start += trackers.HTTPBatchSize {
		if ctx.Err() != nil {
			break
		}
		end := min(start+trackers.HTTPBatchSize, len(hashes))
		chunk := hashes[start:end]
		select {
		case chunkGate <- struct{}{}:
		case <-ctx.Done():
			break chunkLoop
		}
		chunkWg.Add(1)
		go func(chunk []string) {
			defer chunkWg.Done()
			defer func() { <-chunkGate }()

			chunkCtx, cancelChunk := context.WithTimeout(ctx, publicTrackerTimeout)
			defer cancelChunk()

			var resMu sync.Mutex
			best := make(map[string]trackers.Entry, len(chunk))
			anyResponded := false

			var trWg sync.WaitGroup
			for _, trackerURL := range s.answeringTrackers(endpoints, time.Now()) {
				trWg.Add(1)
				go func(trackerURL string) {
					defer trWg.Done()
					if !s.acquireSeederSlot(chunkCtx) {
						return
					}
					defer s.releaseSeederSlot()

					started := time.Now()
					var entries map[string]trackers.Entry
					var ok bool
					if strings.HasPrefix(trackerURL, "udp://") {
						entries, ok = trackers.ScrapeUDP(chunkCtx, s.Network, s.trackerIPAllowed, target, trackerURL, chunk)
					} else {
						entries, ok = trackers.ScrapeHTTP(chunkCtx, client, target, trackerURL, chunk)
					}
					if !ok {
						// A quick refusal delays nothing, and a request that waited for
						// its slot had too little time to tell.
						if ctx.Err() == nil && time.Since(started) >= publicTrackerTimeout/2 {
							s.setTrackerSilent(trackerURL, true, time.Now())
						}
						return
					}
					s.setTrackerSilent(trackerURL, false, time.Now())
					resMu.Lock()
					anyResponded = true
					for h, entry := range entries {
						prev, exists := best[h]
						if !exists || entry.Seeders > prev.Seeders || (entry.Seeders == prev.Seeders && entry.Leechers > prev.Leechers) {
							best[h] = entry
						}
					}
					resMu.Unlock()
				}(trackerURL)
			}
			trWg.Wait()

			results := make(map[string]model.CatalogSeeders, len(chunk))
			for _, h := range chunk {
				if entry, ok := best[h]; ok {
					var leechers *int
					if entry.HasLeechers {
						leechers = intPtr(entry.Leechers)
					}
					results[h] = model.CatalogSeeders{
						State:    "known",
						Seeders:  intPtr(entry.Seeders),
						Leechers: leechers,
					}
				} else {
					results[h] = model.CatalogSeeders{State: "unknown"}
				}
			}
			// Persist when at least one tracker responded or the per-tracker timeout
			// elapsed without caller cancellation.
			onChunk(results, anyResponded || ctx.Err() == nil)
		}(chunk)
	}
	chunkWg.Wait()
}

func catalogSeedersFromEntry(entry trackers.Entry) model.CatalogSeeders {
	var leechers *int
	if entry.HasLeechers {
		leechers = intPtr(entry.Leechers)
	}
	return model.CatalogSeeders{
		State:    "known",
		Seeders:  intPtr(entry.Seeders),
		Leechers: leechers,
	}
}

func unknownSeedersMap(hashes []string) map[string]model.CatalogSeeders {
	out := make(map[string]model.CatalogSeeders, len(hashes))
	for _, h := range hashes {
		out[h] = model.CatalogSeeders{State: "unknown"}
	}
	return out
}

func chunkSeedersFromEntries(hashes []string, entries map[string]trackers.Entry) map[string]model.CatalogSeeders {
	results := make(map[string]model.CatalogSeeders, len(hashes))
	for _, h := range hashes {
		if entry, found := entries[h]; found {
			results[h] = catalogSeedersFromEntry(entry)
		} else {
			results[h] = model.CatalogSeeders{State: "unknown"}
		}
	}
	return results
}

func onlyLastHashReturned(entries map[string]trackers.Entry, chunk []string) bool {
	if len(chunk) < 2 || len(entries) != 1 {
		return false
	}
	_, hasLast := entries[chunk[len(chunk)-1]]
	return hasLast
}

func (s *trackerService) scrapePrivateSingleHashes(
	ctx context.Context,
	client *http.Client,
	scope, target, announceURL string,
	hashes []string,
	onChunk func(map[string]model.CatalogSeeders, bool),
) {
	limit := min(len(hashes), maxSingleHashScrapeHashes)
	if limit < len(hashes) {
		onChunk(unknownSeedersMap(hashes[limit:]), false)
	}
	var unsupported atomic.Bool
	var wg sync.WaitGroup
	gate := make(chan struct{}, 2)

singleLoop:
	for _, h := range hashes[:limit] {
		if ctx.Err() != nil || unsupported.Load() {
			break
		}
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			break singleLoop
		}
		wg.Add(1)
		go func(hash string) {
			defer wg.Done()
			defer func() { <-gate }()
			if unsupported.Load() || !s.acquireSeederSlot(ctx) {
				return
			}
			defer s.releaseSeederSlot()

			reqCtx, cancelReq := context.WithTimeout(ctx, privateTrackerTimeout)
			defer cancelReq()
			entries, status := trackers.ScrapeHTTPDetailed(reqCtx, client, target, announceURL, []string{hash})
			if status == trackers.Unsupported {
				unsupported.Store(true)
				s.setTrackerCapability(scope, true, false, time.Now())
				onChunk(map[string]model.CatalogSeeders{hash: {State: "unknown"}}, false)
				return
			}
			if status == trackers.OK {
				onChunk(chunkSeedersFromEntries([]string{hash}, entries), ctx.Err() == nil)
				return
			}
			onChunk(map[string]model.CatalogSeeders{hash: {State: "unknown"}}, ctx.Err() == nil)
		}(h)
	}
	wg.Wait()
}

func (s *trackerService) scrapePrivateHashes(
	ctx context.Context,
	scope, provider, announceURL string,
	hashes []string,
	onChunk func(map[string]model.CatalogSeeders, bool),
) {
	u, err := url.Parse(announceURL)
	if err != nil {
		onChunk(unknownSeedersMap(hashes), false)
		return
	}
	target := "source:" + provider

	if u.Scheme == "udp" {
		if !s.acquireSeederSlot(ctx) {
			return
		}
		defer s.releaseSeederSlot()
		udpCtx, cancelUDP := context.WithTimeout(ctx, max(privateTrackerTimeout, time.Duration(len(hashes)/trackers.UDPBatchSize+1)*2*time.Second))
		defer cancelUDP()
		entries, ok := trackers.ScrapeUDP(udpCtx, s.Network, s.trackerIPAllowed, target, announceURL, hashes)
		if !ok {
			onChunk(unknownSeedersMap(hashes), ctx.Err() == nil)
			return
		}
		onChunk(chunkSeedersFromEntries(hashes, entries), ctx.Err() == nil)
		return
	}

	client := s.TrackerHTTP
	if client == nil {
		client = trackers.NewHTTPClient(s.Network, s.trackerIPAllowed)
	}
	if _, supported := trackers.HTTPScrapeURL(announceURL); !supported {
		onChunk(unknownSeedersMap(hashes), false)
		return
	}

	if s.isTrackerScopeSingleHash(scope, time.Now()) {
		s.scrapePrivateSingleHashes(ctx, client, scope, target, announceURL, hashes, onChunk)
		return
	}

	// Probe the first batch before fanning out remaining batches so unsupported
	// trackers (403/404) or single-hash-only trackers are detected in one step.
	firstEnd := min(trackers.HTTPBatchSize, len(hashes))
	firstChunk := hashes[:firstEnd]
	if !s.acquireSeederSlot(ctx) {
		return
	}
	reqCtx, cancelReq := context.WithTimeout(ctx, privateTrackerTimeout)
	entries, status := trackers.ScrapeHTTPDetailed(reqCtx, client, target, announceURL, firstChunk)
	cancelReq()
	s.releaseSeederSlot()

	if status == trackers.Unsupported {
		s.setTrackerCapability(scope, true, false, time.Now())
		onChunk(unknownSeedersMap(hashes), false)
		return
	}

	// If a multi-hash batch was rejected (400/414) or returned empty / only the
	// last hash (typical of trackers reading $_GET['info_hash']), probe chunk[0]
	// alone once to determine whether single-hash scraping works.
	shouldProbeSingle := len(firstChunk) > 1 && (status == trackers.BatchRejected ||
		(status == trackers.OK && (len(entries) == 0 || (len(firstChunk) > 2 && onlyLastHashReturned(entries, firstChunk)))))
	if shouldProbeSingle && ctx.Err() == nil {
		if s.acquireSeederSlot(ctx) {
			probeCtx, cancelProbe := context.WithTimeout(ctx, privateTrackerTimeout)
			probeEntries, probeStatus := trackers.ScrapeHTTPDetailed(probeCtx, client, target, announceURL, firstChunk[:1])
			cancelProbe()
			s.releaseSeederSlot()
			if probeStatus == trackers.Unsupported {
				s.setTrackerCapability(scope, true, false, time.Now())
				onChunk(unknownSeedersMap(hashes), false)
				return
			}
			if probeStatus == trackers.OK {
				if _, found := probeEntries[firstChunk[0]]; found {
					s.setTrackerCapability(scope, false, true, time.Now())
					resolved := map[string]model.CatalogSeeders{
						firstChunk[0]: catalogSeedersFromEntry(probeEntries[firstChunk[0]]),
					}
					remaining := make([]string, 0, len(hashes)-1)
					for _, h := range hashes[1:] {
						if status == trackers.OK {
							if entry, ok := entries[h]; ok {
								resolved[h] = catalogSeedersFromEntry(entry)
								continue
							}
						}
						remaining = append(remaining, h)
					}
					onChunk(resolved, ctx.Err() == nil)
					if len(remaining) > 0 {
						s.scrapePrivateSingleHashes(ctx, client, scope, target, announceURL, remaining, onChunk)
					}
					return
				}
			}
		}
	}

	if status == trackers.OK {
		onChunk(chunkSeedersFromEntries(firstChunk, entries), ctx.Err() == nil)
	} else {
		onChunk(unknownSeedersMap(firstChunk), ctx.Err() == nil)
		if status == trackers.BatchRejected {
			if firstEnd < len(hashes) {
				onChunk(unknownSeedersMap(hashes[firstEnd:]), false)
			}
			return
		}
	}

	if firstEnd >= len(hashes) {
		return
	}

	var chunkWg sync.WaitGroup
	chunkGate := make(chan struct{}, 2)

privateChunkLoop:
	for start := firstEnd; start < len(hashes); start += trackers.HTTPBatchSize {
		if ctx.Err() != nil || s.isTrackerScopeUnsupported(scope, time.Now()) {
			break
		}
		end := min(start+trackers.HTTPBatchSize, len(hashes))
		chunk := hashes[start:end]
		select {
		case chunkGate <- struct{}{}:
		case <-ctx.Done():
			break privateChunkLoop
		}
		chunkWg.Add(1)
		go func(chunk []string) {
			defer chunkWg.Done()
			defer func() { <-chunkGate }()
			if s.isTrackerScopeUnsupported(scope, time.Now()) || !s.acquireSeederSlot(ctx) {
				return
			}
			defer s.releaseSeederSlot()

			reqCtx, cancelReq := context.WithTimeout(ctx, privateTrackerTimeout)
			defer cancelReq()
			chunkEntries, chunkStatus := trackers.ScrapeHTTPDetailed(reqCtx, client, target, announceURL, chunk)
			if chunkStatus == trackers.Unsupported {
				s.setTrackerCapability(scope, true, false, time.Now())
				onChunk(unknownSeedersMap(chunk), false)
				return
			}
			if chunkStatus == trackers.OK {
				onChunk(chunkSeedersFromEntries(chunk, chunkEntries), ctx.Err() == nil)
				return
			}
			onChunk(unknownSeedersMap(chunk), ctx.Err() == nil)
		}(chunk)
	}
	chunkWg.Wait()
}
