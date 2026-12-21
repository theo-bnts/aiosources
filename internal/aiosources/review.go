package aiosources

import (
	"context"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func (s *identifier) ReviewCandidates(ctx context.Context, query, kind string, filters ...model.CatalogSearchFilters) ([]model.AIOWork, error) {
	query = strings.TrimSpace(query)
	return s.DB.AIOReviewCandidates(ctx, query, release.Normalize(query), kind, filters...)
}

func (s *identifier) SaveReview(ctx context.Context, occurrence string, input model.AIOReviewInput) error {
	if err := s.DB.SaveAIOReview(ctx, occurrence, input); err != nil {
		return err
	}
	s.wakeAutomation()
	s.wakeAlerts()
	return nil
}
