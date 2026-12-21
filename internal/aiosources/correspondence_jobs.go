package aiosources

import (
	"context"
	"errors"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

const correspondenceBatchSize = 50
const correspondenceChunkSize = 10

func (s *identifier) drainCorrespondences(ctx context.Context, history *operationHistory) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		scopes, err := s.DB.ClaimCorrespondenceScopes(ctx, correspondenceBatchSize)
		if err != nil || len(scopes) == 0 {
			return err
		}
		for start := 0; start < len(scopes); start += correspondenceChunkSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			chunk := scopes[start:min(start+correspondenceChunkSize, len(scopes))]
			var groups, enriched int
			err := retryIdentificationTransaction(ctx, func() error {
				var err error
				groups, _, enriched, err = s.DB.ProcessCorrespondenceBatch(ctx, chunk, release.BuildCorrespondences)
				return err
			})
			if err != nil {
				return err
			}
			if enriched > 0 {
				s.wakeAlerts()
			}
			if history != nil {
				if groups > 0 {
					history.run.Results["correspondence_groups"] += int64(groups)
				}
				if enriched > 0 {
					history.run.Results["correspondence_enriched"] += int64(enriched)
				}
				history.checkpoint(ctx, "correspondences")
			}
		}
	}
}

func (s *identifier) StartCorrespondenceRecompute(ctx context.Context) error {
	if err := s.DB.QueueAllReleaseCorrespondences(ctx); err != nil {
		return err
	}
	err := s.StartMatch()
	if errors.Is(err, model.ErrBusy) {
		s.wakeAutomation()
		return nil
	}
	return err
}

func (s *identifier) UnlinkCorrespondenceMember(ctx context.Context, groupID int64, occurrenceID string) (int64, error) {
	return s.DB.UnlinkReleaseCorrespondenceMember(ctx, groupID, occurrenceID, release.BuildCorrespondences)
}

func (s *identifier) RestoreCorrespondenceExclusion(ctx context.Context, groupID int64, occurrenceID string) (int64, error) {
	return s.DB.RestoreReleaseCorrespondenceExclusion(ctx, groupID, occurrenceID, release.BuildCorrespondences)
}
