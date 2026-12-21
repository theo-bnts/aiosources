package aiosources

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/theo-bnts/aiosources/internal/matching"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func retryIdentificationTransaction(ctx context.Context, transaction func() error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := transaction()
		var failure interface{ SQLState() string }
		if attempt >= 2 || !errors.As(err, &failure) {
			return err
		}
		switch failure.SQLState() {
		case "40001", "40P01":
			if err := outbound.Wait(ctx, 100*time.Millisecond<<attempt); err != nil {
				return err
			}
		default:
			return err
		}
	}
}

func (s *identifier) drainMatching(ctx context.Context, history *operationHistory) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		policy, err := s.DB.Runtime.RuntimeValues(ctx, "identification")
		if err != nil {
			return err
		}
		rows, err := s.DB.AIOMatchBatch(ctx, policy["queue_batch"])
		if err != nil || len(rows) == 0 {
			return err
		}
		group, work := errgroup.WithContext(ctx)
		workers := s.DB.AIOMatchWorkers()
		if policy["workers"] > 0 {
			workers = policy["workers"]
		}
		group.SetLimit(workers)
		// Retain parallelism for a short queue, and amortize candidate discovery
		// across more variants when enough work exists to fill every worker.
		batchSize := max(min(10, policy["transaction_batch"]), min(policy["transaction_batch"], (len(rows)+workers-1)/workers))
		outcomes := make([][]model.AIOMatchResult, (len(rows)+batchSize-1)/batchSize)
		for start := 0; start < len(rows); start += batchSize {
			chunk, index := rows[start:min(start+batchSize, len(rows))], start/batchSize
			group.Go(func() error {
				return retryIdentificationTransaction(work, func() error {
					results, err := s.DB.MatchAIOBatch(work, chunk, matching.Decide)
					outcomes[index] = results
					return err
				})
			})
		}
		err = group.Wait()
		processed := 0
		matchedWorks := []int64{}
		for _, results := range outcomes {
			for _, result := range results {
				history.run.Processed++
				history.run.Results[result.Status]++
				processed++
				if result.Status == "matched" && result.Work != nil && result.Work.ID > 0 {
					matchedWorks = append(matchedWorks, result.Work.ID)
				}
			}
		}
		if len(matchedWorks) > 0 {
			s.wakeAlertsForWorks(ctx, matchedWorks)
		}
		history.checkpoint(ctx, "identification")
		if err != nil {
			return err
		}
		if processed == 0 {
			// An import may own every picked row. Back off instead of spinning
			// against those locks; the durable queue remains authoritative.
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
}
