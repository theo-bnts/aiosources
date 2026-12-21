package store

import (
	"maps"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type decisionCountRow struct {
	total     int64
	matched   int64
	ambiguous int64
	unmatched int64
	pending   int64
}

func (row *decisionCountRow) add(result string, count int64) {
	row.total += count
	switch result {
	case "matched":
		row.matched += count
	case "ambiguous":
		row.ambiguous += count
	case "unmatched":
		row.unmatched += count
	case "pending":
		row.pending += count
	}
}

func (row *decisionCountRow) merge(other decisionCountRow) {
	row.total += other.total
	row.matched += other.matched
	row.ambiguous += other.ambiguous
	row.unmatched += other.unmatched
	row.pending += other.pending
}

type decisionEpochWatermark struct {
	count int64
	minID int64
	maxID int64
	sumID int64
}

type decisionCountsSnapshot struct {
	byProvider              map[string]decisionCountRow
	matchedByTypeByProvider map[string]model.AIOMatchedByType
	totals                  decisionCountRow
	matchedByType           model.AIOMatchedByType
	providerEpochs          map[string]decisionEpochWatermark
	snapshot                string
	computeDuration         time.Duration
}

func newDecisionCountsSnapshot() decisionCountsSnapshot {
	return decisionCountsSnapshot{
		byProvider:              map[string]decisionCountRow{},
		matchedByTypeByProvider: map[string]model.AIOMatchedByType{},
		providerEpochs:          map[string]decisionEpochWatermark{},
	}
}

func addMatchedByType(dst *model.AIOMatchedByType, mediaType string, count int64) {
	switch mediaType {
	case "movie", "tv":
		dst.Videos += count
	case "game":
		dst.Games += count
	case "software":
		dst.Software += count
	case "music":
		dst.Music += count
	case "book":
		dst.Books += count
	}
}

func mergeMatchedByType(dst *model.AIOMatchedByType, src model.AIOMatchedByType) {
	dst.Videos += src.Videos
	dst.Games += src.Games
	dst.Software += src.Software
	dst.Music += src.Music
	dst.Books += src.Books
}

func (s *decisionCountsSnapshot) record(providerID, result, mediaType string, count int64) {
	row := s.byProvider[providerID]
	row.add(result, count)
	s.byProvider[providerID] = row
	s.totals.add(result, count)
	if result == "matched" {
		byType := s.matchedByTypeByProvider[providerID]
		addMatchedByType(&byType, mediaType, count)
		s.matchedByTypeByProvider[providerID] = byType
		addMatchedByType(&s.matchedByType, mediaType, count)
	}
}

func (s *decisionCountsSnapshot) merge(part decisionCountsSnapshot) {
	for providerID, row := range part.byProvider {
		merged := s.byProvider[providerID]
		merged.merge(row)
		s.byProvider[providerID] = merged
	}
	for providerID, byType := range part.matchedByTypeByProvider {
		merged := s.matchedByTypeByProvider[providerID]
		mergeMatchedByType(&merged, byType)
		s.matchedByTypeByProvider[providerID] = merged
	}
	s.totals.merge(part.totals)
	mergeMatchedByType(&s.matchedByType, part.matchedByType)
}

func (s decisionCountsSnapshot) clone() decisionCountsSnapshot {
	cloned := decisionCountsSnapshot{
		byProvider:              maps.Clone(s.byProvider),
		matchedByTypeByProvider: maps.Clone(s.matchedByTypeByProvider),
		totals:                  s.totals,
		matchedByType:           s.matchedByType,
		providerEpochs:          maps.Clone(s.providerEpochs),
		snapshot:                s.snapshot,
		computeDuration:         s.computeDuration,
	}
	if cloned.byProvider == nil {
		cloned.byProvider = map[string]decisionCountRow{}
	}
	if cloned.matchedByTypeByProvider == nil {
		cloned.matchedByTypeByProvider = map[string]model.AIOMatchedByType{}
	}
	if cloned.providerEpochs == nil {
		cloned.providerEpochs = map[string]decisionEpochWatermark{}
	}
	return cloned
}

func (s *decisionCountsSnapshot) recomputeTotals() {
	s.totals = decisionCountRow{}
	for _, row := range s.byProvider {
		s.totals.merge(row)
	}
	s.matchedByType = model.AIOMatchedByType{}
	for _, byType := range s.matchedByTypeByProvider {
		mergeMatchedByType(&s.matchedByType, byType)
	}
}
