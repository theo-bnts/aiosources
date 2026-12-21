package aiosources

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
)

// Overlap slow upstream responses without increasing the shared provider rate.
// Each hash retains its own fresh ownership check and durable cleanup record.
func (s *debridCache) checkADResource(ctx context.Context, key string, hashes []string, generation int64, history *operationHistory) error {
	work, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	input := make(chan string)
	type result struct {
		availability model.AIOAvailability
		err          error
	}
	output := make(chan result, 4)
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer close(input)
		for _, hash := range hashes {
			select {
			case input <- hash:
			case <-work.Done():
				return
			}
		}
	}()
	var timeoutErr atomic.Pointer[debrid.Error]
	for range min(4, len(hashes)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for hash := range input {
				availability, err := s.adCheck(work, key, hash)
				if err != nil {
					var pe *debrid.Error
					if errors.As(err, &pe) && pe.Code == "timeout" {
						timeoutErr.CompareAndSwap(nil, pe)
					}
				}
				select {
				case output <- result{availability, err}:
				case <-work.Done():
					return
				}
			}
		}()
	}
	var failure error
	succeeded := 0
	for range hashes {
		select {
		case <-ctx.Done():
			cancel()
			workers.Wait()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && succeeded == 0 {
				if pe := timeoutErr.Load(); pe != nil {
					return pe
				}
			}
			return ctx.Err()
		case result := <-output:
			if result.err != nil {
				if err := ctx.Err(); err != nil {
					if errors.Is(err, context.DeadlineExceeded) && succeeded == 0 {
						var pe *debrid.Error
						if errors.As(result.err, &pe) && pe.Code == "timeout" {
							return pe
						}
					}
					return err
				}
				history.run.Errors++
				failure = result.err
				if debrid.StopChecks(failure) {
					return failure
				}
				continue
			}
			result.availability.Generation = generation
			if err := s.DB.Availability.SaveAIOAvailability(ctx, "alldebrid", fingerprint(key), result.availability); err != nil {
				return err
			}
			succeeded++
			notifyFlight(ctx, result.availability)
			history.run.Processed++
			if result.availability.Cached {
				history.run.Results["cached"]++
			} else {
				history.run.Results["uncached"]++
			}
			if history.run.Processed%100 == 0 {
				history.checkpoint(ctx, "availability")
			}
		}
	}
	if succeeded > 0 {
		return nil
	}
	return failure
}
