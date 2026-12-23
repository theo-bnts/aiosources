package settings

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type Runtime struct {
	pool     *pgxpool.Pool
	ttl      time.Duration
	snapshot postgres.Snapshot[map[string]model.RuntimeSection]
}

func NewRuntime(pool *pgxpool.Pool, ttl time.Duration) *Runtime {
	return &Runtime{pool: pool, ttl: ttl}
}

func (s *Runtime) RuntimeSection(ctx context.Context, section string) (model.RuntimeSection, error) {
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

func (s *Runtime) UpdateRuntimeSection(ctx context.Context, section string, input model.RuntimeSection) error {
	if !input.Valid(section) {
		return model.ErrInvalid
	}
	encoded, err := json.Marshal(input.Values)
	if err != nil {
		return model.ErrInvalid
	}
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin runtime settings update", err)
		}
		defer postgres.Rollback(tx)
		result, err := tx.Exec(ctx, `UPDATE aiosources.runtime_settings SET values=$2,revision=revision+1 WHERE section=$1 AND revision=$3`, section, encoded, input.Revision)
		if err != nil {
			return postgres.Wrap("save runtime settings", err)
		}
		if result.RowsAffected() != 1 {
			return model.ErrConflict
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return err
		}
		return postgres.Wrap("commit runtime settings", tx.Commit(ctx))
	})
	if err != nil {
		return err
	}
	s.InvalidateRuntimeSettings()
	return nil
}

func (s *Runtime) InvalidateRuntimeSettings() {
	s.snapshot.Invalidate()
}

// Provider calls share one short-lived snapshot across all sections.
func (s *Runtime) RuntimeValue(ctx context.Context, section, key string) (int, error) {
	if _, ok := model.RuntimeFields(section)[key]; !ok {
		return 0, model.ErrInvalid
	}
	sections, err := s.snapshot.Get(ctx, s.ttl, s.loadRuntimeSettings)
	if err != nil {
		return 0, err
	}
	return sections[section].Values[key], nil
}

func (s *Runtime) RuntimeValues(ctx context.Context, section string) (map[string]int, error) {
	if model.RuntimeFields(section) == nil {
		return nil, model.ErrInvalid
	}
	sections, err := s.snapshot.Get(ctx, s.ttl, s.loadRuntimeSettings)
	if err != nil {
		return nil, err
	}
	return maps.Clone(sections[section].Values), nil
}

func (s *Runtime) loadRuntimeSettings(ctx context.Context) (map[string]model.RuntimeSection, error) {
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

func (s *Runtime) ConnectionTimeout(ctx context.Context, format string) (time.Duration, error) {
	seconds, err := s.RuntimeValue(ctx, "connections", format+"_seconds")
	return time.Duration(seconds) * time.Second, err
}
