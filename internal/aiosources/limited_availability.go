package aiosources

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

type availabilityPlan struct {
	states map[string]map[string]model.AIOAvailability
	keys   map[string]string
	public bool
	// trigger names who asked, for the operation history.
	trigger string
	choices fileChoices
}

// fileChoices remembers the files chosen for one request, which always asks for
// the same title. Large packs are slow to read and are examined several times.
type fileChoices map[fileList]fileChoice

type fileList struct {
	first *model.AIOFile
	count int
}

type fileChoice struct {
	file  model.AIOFile
	found bool
}

func (c fileChoices) selectFile(files []model.AIOFile, r release.Resource) (model.AIOFile, bool) {
	if len(files) == 0 {
		return model.AIOFile{}, false
	}
	key := fileList{first: &files[0], count: len(files)}
	choice, known := c[key]
	if !known {
		choice.file, choice.found = release.SelectFile(files, r)
		c[key] = choice
	}
	return choice.file, choice.found
}

// Loading known observations never starts provider work. All selected hashes
// participate, so a result limit can prioritize already-known cache hits.
func (s *debridCache) planAvailability(ctx context.Context, c model.AIOConfig, hashes []string, visitor *PublicInstallation) (*availabilityPlan, error) {
	p := &availabilityPlan{states: map[string]map[string]model.AIOAvailability{}, keys: map[string]string{}, choices: fileChoices{}, public: visitor != nil, trigger: visitor.origin("playback")}
	for _, service := range model.DebridServices() {
		key := ""
		if visitor != nil {
			key = visitor.Services[service]
		} else if ref := c.DebridSecret(service); ref != "" {
			var err error
			key, err = s.key(ctx, ref)
			if err != nil {
				return nil, err
			}
		}
		if key == "" {
			continue
		}
		p.keys[service] = key
		p.states[service] = map[string]model.AIOAvailability{}
		if err := s.readPlannedAvailability(ctx, c, p, service, hashes); err != nil {
			return nil, err
		}
	}
	return p, nil
}

type plannedServiceData struct {
	shared      []model.AIOAvailability
	account     []model.AIOAvailability
	deepbridObs []model.AIOAvailability
}

func (s *debridCache) readServicePlannedAvailability(ctx context.Context, c model.AIOConfig, p *availabilityPlan, service string, hashes []string) (plannedServiceData, error) {
	var data plannedServiceData
	after := time.Now().Add(-time.Duration(c.CacheMinutes) * time.Minute)
	shared, err := s.DB.Availability.SharedAvailability(ctx, service, hashes, after)
	if err != nil {
		return data, err
	}
	data.shared = shared
	if !p.public {
		account, err := s.DB.Availability.AIOAvailability(ctx, service, fingerprint(p.keys[service]), hashes, after)
		if err != nil {
			return data, err
		}
		data.account = account
	} else if service == "deepbrid" {
		generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
		if err != nil {
			return data, err
		}
		for _, hash := range hashes {
			if item := s.visitorPreparation(service, p.keys[service], hash); item.Generation == generation && len(item.Files) > 0 {
				data.deepbridObs = append(data.deepbridObs, model.AIOAvailability{Hash: hash, Cached: true, Files: item.Files, CheckedAt: time.Now()})
			}
		}
	}
	return data, nil
}

func mergePlannedServiceData(target map[string]model.AIOAvailability, service string, data plannedServiceData) {
	for _, a := range data.shared {
		target[a.Hash] = a
	}
	if len(data.account) > 0 {
		mergeAccountAvailability(target, service, data.account)
	}
	for _, a := range data.deepbridObs {
		target[a.Hash] = a
	}
}

func (s *debridCache) readPlannedAvailability(ctx context.Context, c model.AIOConfig, p *availabilityPlan, service string, hashes []string) error {
	data, err := s.readServicePlannedAvailability(ctx, c, p, service, hashes)
	if err != nil {
		return err
	}
	mergePlannedServiceData(p.states[service], service, data)
	return nil
}

// A cache target limits new work, not the truth of previously saved evidence.
// Batches never contain more hashes than the remaining target and only one per
// service starts at a time. An administrator batch is shared with identical
// requests, so it finishes and saves its results even if this caller leaves.
func (s *debridCache) limitedAvailability(ctx context.Context, c model.AIOConfig, resource string, hashes []string, p *availabilityPlan, target int, r release.Resource, allowNoFiles map[string]bool) (map[string]map[string]model.AIOAvailability, error) {
	states, _, err := s.limitedAvailabilityWithErrors(ctx, c, resource, hashes, p, target, r, allowNoFiles)
	return states, err
}

func (s *debridCache) limitedAvailabilityWithErrors(ctx context.Context, c model.AIOConfig, resource string, hashes []string, p *availabilityPlan, target int, r release.Resource, allowNoFiles map[string]bool) (map[string]map[string]model.AIOAvailability, map[string]string, error) {
	unique := []string{}
	seen := map[string]bool{}
	for _, hash := range hashes {
		if !seen[hash] {
			unique = append(unique, hash)
			seen[hash] = true
		}
	}
	count := func() int {
		n := 0
		for _, states := range p.states {
			for _, hash := range unique {
				if a, ok := states[hash]; ok && a.Cached {
					if _, file := p.choices.selectFile(a.Files, r); file || (r.Episode == nil && len(a.Files) == 0 && allowNoFiles[hash]) {
						n++
					}
				}
			}
		}
		return n
	}
	check, cancel := responseWorkContext(ctx, time.Duration(c.ResponseSeconds)*time.Second)
	defer cancel()
	var negativeRetryBefore time.Time
	if !p.public {
		delay, err := s.DB.Runtime.RuntimeValue(ctx, "debrid_retries", "delay_minutes")
		if err != nil {
			return nil, nil, err
		}
		negativeRetryBefore = time.Now().Add(-time.Duration(delay) * time.Minute)
	}
	stopped := map[string]bool{}
	progressed := map[string]bool{}
	serviceErrors := map[string]string{}
	type batchJob struct {
		service string
		key     string
		todo    []string
		prior   map[string]time.Time
	}
	for start := 0; start < len(unique) && count() < target && check.Err() == nil; {
		remainingTarget := target - count()
		end := min(len(unique), start+min(100, remainingTarget))
		jobs := []batchJob{}
		for _, service := range model.DebridServices() {
			if p.keys[service] == "" || stopped[service] {
				continue
			}
			todo := []string{}
			for _, hash := range unique[start:end] {
				observed, known := p.states[service][hash]
				// Account misses use the retry clock, rather than staying
				// negative for the entire positive-cache lifetime.
				// checkResourceTriggered still enforces its saved backoff.
				retry := !p.public && !observed.Cached && !observed.CheckedAt.After(negativeRetryBefore)
				if !known || retry {
					todo = append(todo, hash)
				}
			}
			if len(todo) == 0 {
				continue
			}
			todo = todo[:min(len(todo), remainingTarget)]
			prior := make(map[string]time.Time, len(todo))
			for _, hash := range todo {
				if observed, ok := p.states[service][hash]; ok {
					prior[hash] = observed.CheckedAt
				}
			}
			jobs = append(jobs, batchJob{
				service: service,
				key:     p.keys[service],
				todo:    todo,
				prior:   prior,
			})
		}
		if len(jobs) > 0 {
			batchCtx, cancelBatch := context.WithCancel(check)
			var mu sync.Mutex
			var dbErr error
			runJob := func(job batchJob) {
				var items []model.AIOAvailability
				var err error
				if p.public {
					items, err = s.checkPublicService(batchCtx, job.service, job.key, resource, job.todo, p.trigger)
				} else {
					batchResource := resource + ":limited:" + fingerprint(strings.Join(job.todo, ","))
					err = s.joinFlight(batchCtx, job.service, job.key, batchResource, job.todo, c, p.trigger)
				}
				// A provider timeout must not turn successful local results into
				// an HTTP error. Read them with the caller's remaining delivery time.
				data, readErr := s.readServicePlannedAvailability(ctx, c, p, job.service, job.todo)
				mu.Lock()
				defer mu.Unlock()
				if readErr != nil {
					if dbErr == nil {
						dbErr = readErr
					}
					cancelBatch()
					return
				}
				for _, item := range items {
					p.states[job.service][item.Hash] = item
				}
				mergePlannedServiceData(p.states[job.service], job.service, data)
				madeProgress := err == nil || len(items) > 0
				if !madeProgress {
					for _, hash := range job.todo {
						if obs, ok := p.states[job.service][hash]; ok {
							prev := job.prior[hash]
							if prev.IsZero() || obs.CheckedAt.After(prev) {
								madeProgress = true
								break
							}
						}
					}
				}
				if madeProgress {
					progressed[job.service] = true
				}
				if err != nil {
					if !debrid.IsItemError(err) {
						stopped[job.service] = true
					}
					if code := stremio.ServiceErrorCode(err); code != "" {
						if !(code == "timeout" && progressed[job.service] && errors.Is(check.Err(), context.DeadlineExceeded)) {
							serviceErrors[job.service] = code
						}
					}
				}
				if count() >= target {
					cancelBatch()
				}
			}
			if len(jobs) == 1 {
				runJob(jobs[0])
			} else {
				var wg sync.WaitGroup
				for _, job := range jobs {
					wg.Add(1)
					go func(job batchJob) {
						defer wg.Done()
						runJob(job)
					}(job)
				}
				wg.Wait()
			}
			cancelBatch()
			if dbErr != nil {
				return nil, nil, dbErr
			}
		}
		start = end
	}
	for _, service := range model.DebridServices() {
		if key := p.keys[service]; key != "" {
			if serviceErrors[service] == "" {
				if code := s.serviceNotice(service, key); code != "" {
					serviceErrors[service] = code
				}
			}
			s.scheduleServiceAgingRefresh(ctx, service, key, resource, unique, p.states[service], c, p.public, target, p.trigger)
		}
	}
	return p.states, serviceErrors, nil
}
