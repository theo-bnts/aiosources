package aiosources

import (
	"sort"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *trackerService) isTrackerScopeUnsupported(scope string, now time.Time) bool {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if s.trackerCaps == nil {
		return false
	}
	capEntry, ok := s.trackerCaps[scope]
	return ok && now.Before(capEntry.unsupportedUntil)
}

func (s *trackerService) isTrackerScopeSingleHash(scope string, now time.Time) bool {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if s.trackerCaps == nil {
		return false
	}
	capEntry, ok := s.trackerCaps[scope]
	return ok && now.Before(capEntry.singleHashUntil)
}

func (s *trackerService) setTrackerCapability(scope string, unsupported, singleHash bool, now time.Time) {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if s.trackerCaps == nil {
		s.trackerCaps = map[string]trackerCapability{}
	}
	if len(s.trackerCaps) >= maxTrackerCapEntries {
		for k, v := range s.trackerCaps {
			if !now.Before(v.unsupportedUntil) && !now.Before(v.singleHashUntil) {
				delete(s.trackerCaps, k)
			}
		}
		if len(s.trackerCaps) >= maxTrackerCapEntries {
			clear(s.trackerCaps)
		}
	}
	entry := s.trackerCaps[scope]
	if unsupported {
		entry.unsupportedUntil = now.Add(trackerUnsupportedTTL)
	}
	if singleHash {
		entry.singleHashUntil = now.Add(trackerUnsupportedTTL)
	}
	s.trackerCaps[scope] = entry
}

// answeringTrackers leaves out the public trackers that recently let a request
// time out. All of them are asked again when none is left.
func (s *trackerService) answeringTrackers(endpoints []string, now time.Time) []string {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	answering := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		if !now.Before(s.silentTrackers[endpoint]) {
			answering = append(answering, endpoint)
		}
	}
	if len(answering) == 0 {
		return endpoints
	}
	return answering
}

func (s *trackerService) setTrackerSilent(endpoint string, silent bool, now time.Time) {
	s.trackerCapsMu.Lock()
	defer s.trackerCapsMu.Unlock()
	if !silent {
		delete(s.silentTrackers, endpoint)
		return
	}
	if s.silentTrackers == nil {
		s.silentTrackers = map[string]time.Time{}
	}
	s.silentTrackers[endpoint] = now.Add(trackerSeederUnknownTTL)
}

func (s *trackerService) getVisitorSeeder(scope, hash string, generation int64, now time.Time, knownTTL, unknownTTL time.Duration) (model.CatalogSeeders, bool) {
	key := scope + "\x00" + hash
	s.visitorSeedersMu.Lock()
	defer s.visitorSeedersMu.Unlock()
	if s.visitorSeeders == nil {
		return model.CatalogSeeders{}, false
	}
	entry, ok := s.visitorSeeders[key]
	if !ok || entry.generation != generation || now.Before(entry.checkedAt) {
		return model.CatalogSeeders{}, false
	}
	ttl := knownTTL
	if entry.seeders == nil {
		ttl = unknownTTL
	}
	if now.Sub(entry.checkedAt) >= ttl {
		delete(s.visitorSeeders, key)
		return model.CatalogSeeders{}, false
	}
	return catalogSeedersFromCounts(entry.seeders, entry.leechers), true
}

func (s *trackerService) putVisitorSeeders(scope string, entries map[string]model.CatalogSeeders, generation int64, now time.Time, knownTTL time.Duration) {
	if len(entries) == 0 {
		return
	}
	s.visitorSeedersMu.Lock()
	defer s.visitorSeedersMu.Unlock()
	if s.visitorSeeders == nil {
		s.visitorSeeders = map[string]visitorSeederEntry{}
	}
	if len(s.visitorSeeders)+len(entries) > maxVisitorSeederEntries {
		cutoff := now.Add(-knownTTL)
		for k, v := range s.visitorSeeders {
			if v.generation != generation || v.checkedAt.Before(cutoff) {
				delete(s.visitorSeeders, k)
			}
		}
		if len(s.visitorSeeders)+len(entries) > maxVisitorSeederEntries {
			// Evict oldest entries to enforce the hard upper bound.
			type kv struct {
				key       string
				checkedAt time.Time
			}
			all := make([]kv, 0, len(s.visitorSeeders))
			for k, v := range s.visitorSeeders {
				all = append(all, kv{key: k, checkedAt: v.checkedAt})
			}
			sort.Slice(all, func(i, j int) bool { return all[i].checkedAt.Before(all[j].checkedAt) })
			evict := len(s.visitorSeeders) + len(entries) - maxVisitorSeederEntries
			for i := 0; i < evict && i < len(all); i++ {
				delete(s.visitorSeeders, all[i].key)
			}
		}
	}
	for hash, item := range entries {
		var seeders, leechers *int
		if item.State == "known" && item.Seeders != nil {
			seeders = cloneIntPtr(item.Seeders)
			leechers = cloneIntPtr(item.Leechers)
		}
		s.visitorSeeders[scope+"\x00"+hash] = visitorSeederEntry{
			generation: generation,
			seeders:    seeders,
			leechers:   leechers,
			checkedAt:  now,
		}
	}
}

func (s *trackerService) clearVisitorSeeders() {
	s.visitorSeedersMu.Lock()
	clear(s.visitorSeeders)
	s.visitorSeedersMu.Unlock()
	s.trackerCapsMu.Lock()
	clear(s.trackerCaps)
	clear(s.silentTrackers)
	s.trackerCapsMu.Unlock()
}
