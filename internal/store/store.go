// Package store persists collection checkpoints, observations and catalogue fields in PostgreSQL.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	notificationChannel = "aiosources_run_changes"
	providerLeaseDomain = "aiosources.provider.v1\x00"
)

type Store struct {
	runtime            runtimeSettingsCache
	aioConfigCache     ttlCache[model.AIOConfig]
	publicCache        ttlCache[model.PublicAccess]
	networkCache       ttlCache[model.NetworkSettings]
	virustotalCache    ttlCache[model.VirusTotalSettings]
	retentionCache     ttlCache[model.StorageRetentionSettings]
	pool               *pgxpool.Pool
	backgroundPool     *pgxpool.Pool
	collectionPool     *pgxpool.Pool
	connEnv            []string
	databaseName       string
	restoring          atomic.Bool
	mu                 sync.Mutex
	leases             map[string]*runLease
	claimSlots         chan struct{}
	closed             bool
	background         context.Context
	cancel             context.CancelFunc
	refreshCtx         context.Context
	refreshCancel      context.CancelFunc
	refreshWG          sync.WaitGroup
	listeners          sync.WaitGroup
	trendingMu         sync.Mutex
	trendingFlights    map[string]*trendingFlight
	decisionMu         sync.Mutex
	decisionCache      *decisionCountsSnapshot
	decisionFlight     *decisionCountFlight
	decisionGen        uint64
	decisionEpochCount int64
	torznabCountMu     sync.Mutex
	torznabCounts      map[string]torznabCountEntry
	torznabCountGen    uint64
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
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid database connection configuration")
	}
	// Short queries retain their own budget, independently of collection leases
	// and long-running background metadata/matching workers. Give default
	// deployments enough API/Stremio headroom while honoring explicit URL bounds.
	if !hasExplicitPoolMaxConns(databaseURL) && config.MaxConns < 16 {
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
		return nil, databaseError("open database", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, databaseError("connect database", err)
	}
	// Isolate background metadata imports, identification batches, retention and
	// storage measurements so lock waits in workers can never starve sessions,
	// Stremio, Torznab or administration reads.
	backgroundConfig := config.Copy()
	backgroundConfig.MaxConns = 16
	backgroundConfig.MinConns, backgroundConfig.MinIdleConns = 0, 0
	backgroundPool, err := pgxpool.NewWithConfig(ctx, backgroundConfig)
	if err != nil {
		pool.Close()
		return nil, databaseError("open background database pool", err)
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
		return nil, databaseError("open collection sessions", err)
	}
	background, cancel := context.WithCancel(context.Background())
	return &Store{
		pool: pool, backgroundPool: backgroundPool, collectionPool: collectionPool,
		connEnv: buildPostgresEnv(databaseURL, config.ConnConfig), databaseName: config.ConnConfig.Database,
		leases: make(map[string]*runLease), claimSlots: make(chan struct{}, model.MaxCollectionWorkers),
		background: background, cancel: cancel,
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
		return nil, databaseError("begin "+op, err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('max_parallel_workers_per_gather','0',true), set_config('statement_timeout','180s',true)`); err != nil {
		rollback(tx)
		return nil, databaseError("configure "+op, err)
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

// execBatch sends a pgx.Batch on tx, drains every queued Exec result, closes
// the batch cleanly, and wraps any error through databaseError.
func execBatch(ctx context.Context, tx pgx.Tx, batch *pgx.Batch, op string) error {
	if batch.Len() == 0 {
		return nil
	}
	results := tx.SendBatch(ctx, batch)
	for range batch.Len() {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return databaseError(op, err)
		}
	}
	return databaseError(op, results.Close())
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
	s.invalidateRuntimeSettings()
	s.aioConfigCache.invalidate()
	s.publicCache.invalidate()
	s.networkCache.invalidate()
	s.virustotalCache.invalidate()
	s.retentionCache.invalidate()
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
		return nil, nil, databaseError("subscribe to database changes", err)
	}
	if _, err := conn.Exec(listenCtx, "LISTEN "+notificationChannel); err != nil {
		closeConnection(conn)
		cleanup()
		s.listeners.Done()
		return nil, nil, databaseError("subscribe to database changes", err)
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

func providerLockKey(providerID string) int64 {
	sum := sha256.Sum256([]byte(providerLeaseDomain + providerID))
	return int64(binary.BigEndian.Uint64(sum[:8]))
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
	_, _ = s.pool.Exec(ctx, "SELECT pg_notify($1, '')", notificationChannel)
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

func newRunID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", errors.New("cannot generate collection identity")
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	raw := hex.EncodeToString(value[:])
	return raw[:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:], nil
}

// DatabaseError carries the statement label and SQLSTATE without the driver
// message, which can contain connection credentials or record data.
type DatabaseError struct {
	operation string
	sqlState  string
}

func (e *DatabaseError) Error() string {
	if e.sqlState != "" {
		return fmt.Sprintf("%s failed (SQLSTATE %s)", e.operation, e.sqlState)
	}
	return e.operation + " failed"
}

func (e *DatabaseError) SQLState() string { return e.sqlState }

func databaseError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrNotFound
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var sqlState string
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "57014" {
			return context.DeadlineExceeded
		}
		if pgErr.Code == "23505" {
			if pgErr.ConstraintName == "runs_one_active_provider" {
				return model.ErrBusy
			}
			return model.ErrConflict
		}
		sqlState = pgErr.Code
	}
	return &DatabaseError{operation: operation, sqlState: sqlState}
}

func rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

func notify(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_notify($1, '')", notificationChannel)
	return err
}

func pageOptions(opts model.ListOptions) model.ListOptions {
	if opts.Limit <= 0 {
		opts.Limit = 50
	}
	if opts.Limit > 500 {
		opts.Limit = 500
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	if opts.Offset > 1000000 {
		opts.Offset = 1000000
	}
	return opts
}

func jsonObject(value map[string]any) ([]byte, error) {
	if value == nil {
		return []byte("{}"), nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, errors.New("cannot encode structured fields")
	}
	return encoded, nil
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
	return jsonObject(fields)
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
