package store

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type runtimeSettingsCache struct {
	loading  chan struct{}
	epoch    uint64
	mu       sync.Mutex
	until    time.Time
	sections map[string]model.RuntimeSection
}

func (s *Store) RuntimeSection(ctx context.Context, section string) (model.RuntimeSection, error) {
	if model.RuntimeFields(section) == nil {
		return model.RuntimeSection{}, model.ErrInvalid
	}
	var value model.RuntimeSection
	var encoded []byte
	err := s.pool.QueryRow(ctx, `SELECT revision,values FROM aiosources.runtime_settings WHERE section=$1`, section).Scan(&value.Revision, &encoded)
	if err != nil {
		return value, postgres.Wrap("read runtime settings", err)
	}
	if err := json.Unmarshal(encoded, &value.Values); err != nil || !value.Valid(section) {
		return value, model.ErrInvalid
	}
	return value, nil
}

func (s *Store) UpdateRuntimeSection(ctx context.Context, section string, input model.RuntimeSection) error {
	if !input.Valid(section) {
		return model.ErrInvalid
	}
	encoded, err := json.Marshal(input.Values)
	if err != nil {
		return model.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin runtime settings update", err)
	}
	defer postgres.Rollback(tx)
	matchingChanged := false
	if section == "matching" {
		// Fence publication before changing the decision policy. Existing manual
		// reviews remain authoritative; automatic results are queued afresh.
		if _, err := tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
			return postgres.Wrap("lock identification policy", err)
		}
		if err := tx.QueryRow(ctx, `SELECT values<>$1::jsonb FROM aiosources.runtime_settings WHERE section='matching'`, encoded).Scan(&matchingChanged); err != nil {
			return postgres.Wrap("read previous identification policy", err)
		}
	}
	result, err := tx.Exec(ctx, `UPDATE aiosources.runtime_settings SET values=$2,revision=revision+1 WHERE section=$1 AND revision=$3`, section, encoded, input.Revision)
	if err != nil {
		return postgres.Wrap("save runtime settings", err)
	}
	if result.RowsAffected() != 1 {
		return model.ErrConflict
	}
	if matchingChanged {
		if _, err := tx.Exec(ctx, `
DELETE FROM aiosources.aio_release_groups;
DELETE FROM aiosources.aio_release_correspondence_queue;
DELETE FROM aiosources.aio_matches m WHERE NOT EXISTS(SELECT 1 FROM aiosources.aio_match_reviews r WHERE r.provider_id=m.provider_id AND r.source_id=m.source_id AND r.active);
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
 SELECT t.provider_id,t.source_id FROM aiosources.torrents t WHERE NOT EXISTS(
 SELECT 1 FROM aiosources.aio_match_reviews r WHERE r.provider_id=t.provider_id AND r.source_id=t.source_id AND r.active)
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1;
UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1,last_match=NULL;`); err != nil {
			return postgres.Wrap("queue identification policy review", err)
		}
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit runtime settings", err)
	}
	s.invalidateRuntimeSettings()
	return nil
}

func (s *Store) invalidateRuntimeSettings() {
	s.runtime.mu.Lock()
	s.runtime.until = time.Time{}
	s.runtime.epoch++
	s.runtime.mu.Unlock()
}

// A shared one-second snapshot avoids a database read for every provider call.
// Other application replicas pick up saved policies within the same bound.
func (s *Store) RuntimeValue(ctx context.Context, section, key string) (int, error) {
	if _, ok := model.RuntimeFields(section)[key]; !ok {
		return 0, model.ErrInvalid
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		s.runtime.mu.Lock()
		if time.Now().Before(s.runtime.until) {
			value := s.runtime.sections[section].Values[key]
			s.runtime.mu.Unlock()
			return value, nil
		}
		if pending := s.runtime.loading; pending != nil {
			s.runtime.mu.Unlock()
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-pending:
			}
			continue
		}
		pending, epoch := make(chan struct{}), s.runtime.epoch
		s.runtime.loading = pending
		s.runtime.mu.Unlock()
		sections, err := s.loadRuntimeSettings(ctx)
		s.runtime.mu.Lock()
		if err == nil && epoch == s.runtime.epoch {
			s.runtime.sections, s.runtime.until = sections, time.Now().Add(time.Second)
		}
		s.runtime.loading = nil
		close(pending)
		s.runtime.mu.Unlock()
		if err != nil {
			return 0, err
		}
	}
}

func (s *Store) loadRuntimeSettings(ctx context.Context) (map[string]model.RuntimeSection, error) {
	rows, err := s.pool.Query(ctx, `SELECT section,revision,values FROM aiosources.runtime_settings`)
	if err != nil {
		return nil, postgres.Wrap("load runtime policy", err)
	}
	defer rows.Close()
	sections := map[string]model.RuntimeSection{}
	for rows.Next() {
		var name string
		var value model.RuntimeSection
		var encoded []byte
		if err := rows.Scan(&name, &value.Revision, &encoded); err != nil {
			return nil, postgres.Wrap("read runtime policy", err)
		}
		if err := json.Unmarshal(encoded, &value.Values); err != nil || !value.Valid(name) {
			return nil, model.ErrInvalid
		}
		sections[name] = value
	}
	if err := rows.Err(); err != nil {
		return nil, postgres.Wrap("load runtime policy", err)
	}
	if len(sections) != len(model.RuntimeSections()) {
		return nil, model.ErrInvalid
	}
	return sections, nil
}

func (s *Store) RuntimeValues(ctx context.Context, section string) (map[string]int, error) {
	fields := model.RuntimeFields(section)
	if fields == nil {
		return nil, model.ErrInvalid
	}
	// Resolve the whole section from one snapshot, including related bounds.
	if _, err := s.RuntimeValue(ctx, section, firstRuntimeKey(fields)); err != nil {
		return nil, err
	}
	s.runtime.mu.Lock()
	defer s.runtime.mu.Unlock()
	values := make(map[string]int, len(fields))
	for key, value := range s.runtime.sections[section].Values {
		values[key] = value
	}
	return values, nil
}

func firstRuntimeKey(fields map[string]model.RuntimeField) string {
	for key := range fields {
		return key
	}
	return ""
}

func (s *Store) ConnectionTimeout(ctx context.Context, format string) (time.Duration, error) {
	seconds, err := s.RuntimeValue(ctx, "connections", format+"_seconds")
	return time.Duration(seconds) * time.Second, err
}
