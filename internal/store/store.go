// Package store persists collection checkpoints, observations and catalogue fields in PostgreSQL.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/availability"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/operations"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/retention"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
	"github.com/theo-bnts/aiosources/internal/store/internal/statistics"
)

// DatabaseError preserves the public error type for callers of the store.
type DatabaseError = postgres.DatabaseError

// IsTransientError reports whether err is a temporary PostgreSQL failure that
// callers should back off and recover from rather than failing permanently.
func IsTransientError(err error) bool { return postgres.IsTransient(err) }

// ErrorDetail formats a safe, secret-free diagnostic summary for logs.
func ErrorDetail(err error) string { return postgres.ErrorDetail(err) }

// Store owns the connection pools and composes repositories. Repositories
// borrow the pools and never open or close their own database connections.
type Store struct {
	Activity     *auditlog.Log
	Availability *availability.Cache
	Catalog      *catalog.Reader
	Metadata     metadata.Repositories
	Operations   *operations.Journal
	Retention    *retention.Cleanup
	Runs         *runs.Queue
	Connections  *settings.Connections
	Runtime      *settings.Runtime
	Sharing      *sharing.Grants
	Statistics   *statistics.Reports

	aioConfigCache postgres.Snapshot[model.AIOConfig]
	publicCache    postgres.Snapshot[model.PublicAccess]

	pool            *pgxpool.Pool
	backgroundPool  *pgxpool.Pool
	collectionPool  *pgxpool.Pool
	connEnv         []string
	databaseName    string
	restoring       atomic.Bool
	mu              sync.Mutex
	leases          map[string]*runLease
	claimSlots      chan struct{}
	closed          bool
	background      context.Context
	cancel          context.CancelFunc
	refreshCtx      context.Context
	refreshCancel   context.CancelFunc
	refreshWG       sync.WaitGroup
	listeners       sync.WaitGroup
	trendingMu      sync.Mutex
	trendingFlights map[string]*trendingFlight
	decisions       decisionCountCache
	torznabCountMu  sync.Mutex
	torznabCounts   map[string]torznabCountEntry
	torznabCountGen uint64
}

func (s *Store) workerPool() *pgxpool.Pool {
	if s.backgroundPool != nil {
		return s.backgroundPool
	}
	return s.pool
}

func hasExplicitPoolMaxConns(databaseURL string) bool {
	if u, err := url.Parse(databaseURL); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		return u.Query().Has("pool_max_conns")
	}
	for _, field := range strings.Fields(databaseURL) {
		if strings.HasPrefix(field, "pool_max_conns=") {
			return true
		}
	}
	return false
}

type runLease struct {
	mu   sync.Mutex
	conn *pgxpool.Conn
	key  int64
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	return OpenWithCorruptionHandler(ctx, databaseURL, nil)
}

// OpenWithCorruptionHandler stops admitting pooled work on a corruption report
// and calls stop once from the driver. The callback must not wait for shutdown.
func OpenWithCorruptionHandler(ctx context.Context, databaseURL string, stop func(error)) (*Store, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid database connection configuration")
	}
	if stop != nil {
		postgres.StopOnCorruption(config, stop)
	}
	// Short queries retain their own budget, independently of collection leases
	// and long-running background metadata/matching workers. Give default
	// deployments enough API/Stremio headroom while honoring explicit URL bounds.
	explicitPoolMax := hasExplicitPoolMaxConns(databaseURL)
	if !explicitPoolMax && config.MaxConns < 16 {
		config.MaxConns = 16
	}
	if config.MaxConns < 4 {
		config.MaxConns = 4
	}
	if config.ConnConfig.ConnectTimeout == 0 {
		config.ConnConfig.ConnectTimeout = 10 * time.Second
	}
	if config.MaxConnLifetime == 0 {
		config.MaxConnLifetime = 30 * time.Minute
	}
	if config.MaxConnIdleTime == 0 {
		config.MaxConnIdleTime = 5 * time.Minute
	}
	if config.HealthCheckPeriod == 0 {
		config.HealthCheckPeriod = time.Minute
	}
	// Extensions may live beside the application tables, especially when the
	// original database role and schema shared a name. Keep them resolvable after
	// a namespace upgrade while preserving role, URL and server search paths.
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SELECT pg_catalog.set_config('search_path',$1||','||pg_catalog.current_setting('search_path'),false)`, applicationSchema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, postgres.Wrap("open database", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, postgres.Wrap("connect database", err)
	}
	// Isolate background metadata imports, identification batches, retention and
	// storage measurements so lock waits in workers can never starve sessions,
	// Stremio, Torznab or administration reads.
	backgroundConfig := config.Copy()
	if !explicitPoolMax || backgroundConfig.MaxConns > 16 {
		backgroundConfig.MaxConns = 16
	}
	backgroundConfig.MinConns, backgroundConfig.MinIdleConns = 0, 0
	backgroundPool, err := pgxpool.NewWithConfig(ctx, backgroundConfig)
	if err != nil {
		pool.Close()
		return nil, postgres.Wrap("open background database pool", err)
	}
	// A run retains its session advisory lock until it finishes. Keeping these
	// sessions separate supports the entire saved 1-32 range even on small
	// machines, without occupying API, scheduling or recovery connections.
	// Open connections only as imports need them, never all 32 at startup.
	collectionConfig := config.Copy()
	collectionConfig.MaxConns = model.MaxCollectionWorkers
	collectionConfig.MinConns, collectionConfig.MinIdleConns = 0, 0
	collectionPool, err := pgxpool.NewWithConfig(ctx, collectionConfig)
	if err != nil {
		backgroundPool.Close()
		pool.Close()
		return nil, postgres.Wrap("open collection sessions", err)
	}
	background, cancel := context.WithCancel(context.Background())
	runtime := settings.NewRuntime(pool, time.Second)
	return &Store{
		Activity:     auditlog.New(pool),
		Availability: availability.New(pool, backgroundPool),
		Catalog:      catalog.New(pool),
		Metadata:     metadata.New(pool, backgroundPool, runtime),
		Operations:   operations.New(pool, backgroundPool),
		Retention:    retention.New(pool, backgroundPool, runtime),
		Runs:         runs.New(pool),
		Connections:  settings.New(pool),
		Runtime:      runtime,
		Sharing:      sharing.New(pool),
		Statistics:   statistics.New(pool),

		pool:           pool,
		backgroundPool: backgroundPool,
		collectionPool: collectionPool,
		connEnv:        buildPostgresEnv(databaseURL, config.ConnConfig),
		databaseName:   config.ConnConfig.Database,
		leases:         make(map[string]*runLease),
		claimSlots:     make(chan struct{}, model.MaxCollectionWorkers),
		background:     background,
		cancel:         cancel,
	}, nil
}

// Restoring reports whether a full schema restore is actively replacing
// application tables. Background workers use this to pause non-essential ticks.
func (s *Store) Restoring() bool {
	return s != nil && s.restoring.Load()
}

// beginBackgroundRefresh admits a coalesced background read/snapshot goroutine
// bound to both Store lifetime and database-restore maintenance boundaries.
func (s *Store) beginBackgroundRefreshLocked() (context.Context, func(), error) {
	if s.closed {
		return nil, nil, context.Canceled
	}
	if s.restoring.Load() {
		return nil, nil, model.ErrBusy
	}
	if s.refreshCtx == nil {
		parent := s.background
		if parent == nil {
			parent = context.Background()
		}
		s.refreshCtx, s.refreshCancel = context.WithCancel(parent)
	}
	ctx := s.refreshCtx
	s.listeners.Add(1)
	s.refreshWG.Add(1)
	done := func() {
		s.refreshWG.Done()
		s.listeners.Done()
	}
	return ctx, done, nil
}

// drainBackgroundRefreshes cancels and waits for in-flight background snapshot
// refreshers (decision counts, trending) so a schema swap never contends with them.
func (s *Store) drainBackgroundRefreshes() {
	s.mu.Lock()
	cancel := s.refreshCancel
	s.refreshCtx, s.refreshCancel = nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.refreshWG.Wait()
}

// beginBackgroundReadTx starts a read-only transaction with parallel gather
// disabled so large background aggregations do not exhaust container /dev/shm.
func beginBackgroundReadTx(ctx context.Context, pool *pgxpool.Pool, op string) (pgx.Tx, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, postgres.Wrap("begin "+op, err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('max_parallel_workers_per_gather','0',true), set_config('statement_timeout','180s',true)`); err != nil {
		postgres.Rollback(tx)
		return nil, postgres.Wrap("configure "+op, err)
	}
	return tx, nil
}

// truncateUTF8 shortens s to at most maxBytes bytes without splitting a
// multi-byte UTF-8 rune, replacing invalid byte sequences first.
func truncateUTF8(s string, maxBytes int) string {
	s = strings.ToValidUTF8(s, "")
	for len(s) > maxBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		if size <= 0 {
			break
		}
		s = s[:len(s)-size]
	}
	return s
}

// ResetPools discards pooled connections and in-memory query caches so
// recreated tables never collide with cached prepared statement OIDs.
func (s *Store) ResetPools() {
	if s == nil {
		return
	}
	if s.pool != nil {
		s.pool.Reset()
	}
	if s.backgroundPool != nil {
		s.backgroundPool.Reset()
	}
	if s.collectionPool != nil {
		s.collectionPool.Reset()
	}
	s.invalidateConfigCaches()
	s.invalidateDecisionCounts()
}

func (s *Store) invalidateConfigCaches() {
	s.Runtime.InvalidateRuntimeSettings()
	s.aioConfigCache.Invalidate()
	s.publicCache.Invalidate()
	s.Connections.Invalidate()
	s.Retention.InvalidateRetention()
}

func (s *Store) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.cancel()
	leases := make(map[string]*runLease, len(s.leases))
	for id, lease := range s.leases {
		leases[id] = lease
	}
	s.mu.Unlock()
	for id, lease := range leases {
		lease.mu.Lock()
		s.releaseLease(id, lease)
		lease.mu.Unlock()
	}
	s.listeners.Wait()
	s.collectionPool.Close()
	if s.backgroundPool != nil {
		s.backgroundPool.Close()
	}
	s.pool.Close()
}

// SubscribeChanges is a coalescing wake-up stream, not an event log. Callers
// reconcile durable rows on each wake-up, and reconnect if the channel closes.
// Its connection is independent of the pool's collection/transaction budget.
func (s *Store) SubscribeChanges(ctx context.Context) (<-chan struct{}, func(), error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, errors.New("database store is closed")
	}
	s.listeners.Add(1)
	s.mu.Unlock()
	listenCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.background, cancel)
	cleanup := func() { cancel(); stop() }
	conn, err := pgx.ConnectConfig(listenCtx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		cleanup()
		s.listeners.Done()
		return nil, nil, postgres.Wrap("subscribe to database changes", err)
	}
	if _, err := conn.Exec(listenCtx, "LISTEN "+postgres.NotificationChannel); err != nil {
		closeConnection(conn)
		cleanup()
		s.listeners.Done()
		return nil, nil, postgres.Wrap("subscribe to database changes", err)
	}
	changes := make(chan struct{}, 1)
	changes <- struct{}{}
	go func() {
		defer s.listeners.Done()
		defer cleanup()
		defer close(changes)
		defer closeConnection(conn)
		for {
			if _, err := conn.WaitForNotification(listenCtx); err != nil {
				return
			}
			select {
			case changes <- struct{}{}:
			default:
			}
		}
	}()
	return changes, cleanup, nil
}

func closeConnection(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
	// Cancellation can mark pgx closed before its asynchronous network cleanup
	// releases the server session. Wait before attempting orphan recovery.
	select {
	case <-conn.PgConn().CleanupDone():
	case <-ctx.Done():
	}
}

func releaseConnection(conn *pgxpool.Conn, key int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var unlocked bool
	if err := conn.QueryRow(ctx, "SELECT pg_advisory_unlock($1)", key).Scan(&unlocked); err == nil && unlocked {
		conn.Release()
		return
	}
	// Never return a possibly locked or broken session to the pool.
	closeConnection(conn.Hijack())
}

// releaseLease requires lease.mu. It is idempotent when Close races FinishRun.
func (s *Store) releaseLease(id string, lease *runLease) {
	if lease.conn == nil {
		return
	}
	conn := lease.conn
	lease.conn = nil
	s.mu.Lock()
	if s.leases[id] == lease {
		delete(s.leases, id)
	}
	s.mu.Unlock()
	releaseConnection(conn, lease.key)
	<-s.claimSlots
	// A queued successor may already have observed the terminal transaction
	// while its predecessor's session lock was still held. Wake it again only
	// after both the advisory lock and the local claim slot are available.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.pool.Exec(ctx, "SELECT pg_notify($1, '')", postgres.NotificationChannel)
}

func (s *Store) ownedLease(id string) (*runLease, error) {
	s.mu.Lock()
	lease := s.leases[id]
	s.mu.Unlock()
	if lease == nil {
		return nil, model.ErrConflict
	}
	lease.mu.Lock()
	if lease.conn == nil {
		lease.mu.Unlock()
		return nil, model.ErrConflict
	}
	return lease, nil
}

func canonicalFields(value map[string]any) ([]byte, error) {
	value = model.WithoutSwarmCounts(value)
	fields := make(map[string]any, len(value))
	for key, item := range value {
		if item == nil {
			continue
		}
		reflected := reflect.ValueOf(item)
		switch reflected.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if reflected.IsNil() {
				continue
			}
		}
		fields[key] = item
	}
	return postgres.JSONObject(fields)
}

func jsonCursor(cursor json.RawMessage) (any, error) {
	if len(cursor) == 0 {
		return nil, nil
	}
	if !json.Valid(cursor) {
		return nil, errors.New("invalid collection continuation")
	}
	return []byte(cursor), nil
}
