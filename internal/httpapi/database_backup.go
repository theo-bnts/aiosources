package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/vault"
)

const (
	databaseExportPurpose       = "database-backup-export-v1"
	databaseExportTicketTTL     = 5 * time.Minute
	maxConcurrentDatabaseExport = 2
	databaseConfirmHeader       = "X-AIOSources-Confirm"
	databaseConfirmValue        = "replace-database"
	databaseFilenameHeader      = "X-AIOSources-Filename"
	databaseMinFreeMarginBytes  = 64 << 20
)

type databaseExportTicket struct {
	Session  string `json:"session"`
	Filename string `json:"filename"`
	Expires  int64  `json:"expires"`
}

type restoreAuthSnapshot struct {
	sessionID string
	tokenHash []byte
	csrf      string
	record    store.AdminSessionRecord
}

type databaseBackupController struct {
	mu            sync.Mutex
	exports       int
	uploading     bool
	shuttingDown  bool
	restore       model.DatabaseRestoreState
	schemaSwapped bool
	activeSession *restoreAuthSnapshot
	restoreCancel context.CancelFunc
	wg            sync.WaitGroup
}

func (c *databaseBackupController) isSchemaSwapped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.schemaSwapped
}

func (c *databaseBackupController) setSchemaSwapped(swapped bool) {
	c.mu.Lock()
	c.schemaSwapped = swapped
	c.mu.Unlock()
}

// isRestoreActive stays true after a failed rollback: the caller can still read
// its result, while the database remains unusable until a restart.
func (c *databaseBackupController) isRestoreActive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.uploading || c.restore.Status == "running" || c.schemaSwapped
}

func (c *databaseBackupController) maintenanceMessage() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.restore.Status == "failed" {
		return "Restart AIOSources to put the previous database back after a failed restore."
	}
	return "Database restore is in progress. Try again shortly."
}

func (c *databaseBackupController) matchRestoreSession(r *http.Request) (*restoreAuthSnapshot, bool) {
	cookie, err := requestSessionCookie(r)
	if err != nil || len(cookie.Value) != 43 {
		return nil, false
	}
	key := sha256.Sum256([]byte(cookie.Value))
	c.mu.Lock()
	snap := c.activeSession
	c.mu.Unlock()
	if snap == nil || len(snap.tokenHash) != 32 || subtle.ConstantTimeCompare(key[:], snap.tokenHash) != 1 {
		return nil, false
	}
	return snap, true
}

func (c *databaseBackupController) reserveExport() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uploading || c.restore.Status == "running" || c.exports >= maxConcurrentDatabaseExport {
		return false
	}
	c.exports++
	return true
}

func (c *databaseBackupController) releaseExport() {
	c.mu.Lock()
	if c.exports > 0 {
		c.exports--
	}
	c.mu.Unlock()
}

func (c *databaseBackupController) reserveUpload() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shuttingDown || c.uploading || c.restore.Status == "running" || c.exports > 0 {
		return false
	}
	c.uploading = true
	return true
}

func (c *databaseBackupController) cancelUpload() {
	c.mu.Lock()
	c.uploading = false
	c.mu.Unlock()
}

func (c *databaseBackupController) startRestore(filename string, size int64, snap *restoreAuthSnapshot, cancel context.CancelFunc) (model.DatabaseRestoreState, bool) {
	now := time.Now().UTC()
	c.mu.Lock()
	if c.shuttingDown {
		c.uploading = false
		c.mu.Unlock()
		return model.DatabaseRestoreState{}, false
	}
	c.uploading = false
	c.activeSession = snap
	c.restoreCancel = cancel
	c.restore = model.DatabaseRestoreState{
		Status:    "running",
		Phase:     "stopping",
		Filename:  filename,
		Bytes:     size,
		StartedAt: &now,
	}
	state := c.restore
	c.wg.Add(1)
	c.mu.Unlock()
	return state, true
}

func (c *databaseBackupController) setPhase(phase string) {
	c.mu.Lock()
	if c.restore.Status == "running" {
		c.restore.Phase = phase
	}
	c.mu.Unlock()
}

func (c *databaseBackupController) finishRestore(err error) {
	now := time.Now().UTC()
	c.mu.Lock()
	c.uploading = false
	if !c.schemaSwapped {
		c.activeSession = nil
	}
	c.restoreCancel = nil
	c.restore.Phase = ""
	c.restore.FinishedAt = &now
	if err == nil {
		c.restore.Status = "succeeded"
		c.restore.Error = ""
	} else {
		c.restore.Status = "failed"
		c.restore.Error = userFacingBackupError(err)
	}
	c.mu.Unlock()
}

// shutdown cancels any in-flight database restore and waits until rollback and
// maintenance cleanup finish before the process closes its database pools.
func (c *databaseBackupController) shutdown(ctx context.Context) error {
	c.mu.Lock()
	c.shuttingDown = true
	cancel := c.restoreCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *databaseBackupController) snapshot() (exports int, restore model.DatabaseRestoreState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.exports, c.restore
}

func cleanupStaleDatabaseRestores(dataDir string) {
	if dataDir == "" {
		return
	}
	dir := filepath.Join(dataDir, "database-restore")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "restore-") && strings.HasSuffix(entry.Name(), ".dump") {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func (s *server) databaseStagingDir() (string, error) {
	if s.options.DataDir != "" {
		dir := filepath.Join(s.options.DataDir, "database-restore")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", errors.New("could not prepare backup staging directory")
		}
		return dir, nil
	}
	return os.TempDir(), nil
}

func (s *server) registerDatabaseBackupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/storage/database", s.databaseBackupStatusHandler)
	mux.HandleFunc("POST /api/settings/storage/database/export", s.auth.protect(s.prepareDatabaseExport))
	mux.HandleFunc("GET /api/settings/storage/database/export/{ticket}", s.downloadDatabaseExport)
	mux.HandleFunc("POST /api/settings/storage/database/import", s.auth.protect(s.importDatabaseBackup))
}

func (s *server) databaseMaintenanceGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.backup.isSchemaSwapped() {
			next.ServeHTTP(w, r)
			return
		}
		// The probe only checks that PostgreSQL answers, which a restore needs too.
		if r.URL.Path == "/healthz" || r.Method == http.MethodGet && r.URL.Path == "/api/settings/storage/database" {
			next.ServeHTTP(w, r)
			return
		}
		message := s.backup.maintenanceMessage()
		if r.Method == http.MethodGet && r.URL.Path == "/api/session" {
			if snap, ok := s.backup.matchRestoreSession(r); ok {
				writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, CSRFToken: snap.csrf})
				return
			}
			w.Header().Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, message)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if !noStorePath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Retry-After", "5")
		if isTorznabPath(r.URL.Path) {
			torznabError(w, http.StatusServiceUnavailable, 910, message)
			return
		}
		writeError(w, http.StatusServiceUnavailable, message)
	})
}

func (s *server) databaseBackupStatusHandler(w http.ResponseWriter, r *http.Request) {
	if s.backup.isRestoreActive() {
		if _, ok := s.backup.matchRestoreSession(r); ok {
			exports, restore := s.backup.snapshot()
			tools := model.DatabaseBackupTools{ExportAvailable: true, ImportAvailable: true}
			if restore.Status == "failed" {
				tools = model.DatabaseBackupTools{Reason: s.backup.maintenanceMessage()}
			}
			writeJSON(w, http.StatusOK, model.DatabaseBackupStatus{
				Tools:         tools,
				ExportRunning: exports,
				Restore:       restore,
				Busy:          true,
			})
			return
		}
	}
	s.auth.protect(s.databaseBackupStatus)(w, r)
}

func (s *server) databaseBackupStatus(w http.ResponseWriter, r *http.Request) {
	exports, restore := s.backup.snapshot()
	status := model.DatabaseBackupStatus{
		Tools:         s.options.Store.DatabaseBackupTools(r.Context()),
		ExportRunning: exports,
		Restore:       restore,
	}
	if overview, err := s.options.Store.StorageOverview(r.Context()); err == nil {
		status.Running = overview.Running
		status.Indexing = overview.Indexing
	}
	if s.options.AIOSources != nil {
		status.Busy = s.options.AIOSources.DatabaseMaintenanceBusy()
	}
	writeJSON(w, http.StatusOK, status)
}

func validBackupFilename(name string) bool {
	if name == "" || len(name) > 128 || strings.ContainsAny(name, `/\`) || path.Base(name) != name {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '"' || r == ';' {
			return false
		}
	}
	return strings.HasSuffix(name, ".dump")
}

func sanitizeUploadedFilename(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "database-backup.dump"
	}
	raw = strings.ReplaceAll(raw, `\`, "/")
	base := path.Base(raw)
	var out strings.Builder
	for _, r := range base {
		if unicode.IsControl(r) || r == '"' || r == ';' {
			continue
		}
		out.WriteRune(r)
		if out.Len() >= 120 {
			break
		}
	}
	result := strings.TrimSpace(out.String())
	if result == "" || result == "." || result == ".." {
		return "database-backup.dump"
	}
	return result
}

func userFacingBackupError(err error) string {
	if err == nil {
		return ""
	}
	var backupErr *store.BackupError
	if errors.As(err, &backupErr) {
		return backupErr.Message
	}
	if errors.Is(err, vault.ErrMasterKeyMismatch) {
		return "This backup contains encrypted secrets created with a different master key. Restore the matching master key (DATA_DIR/vault.key or MASTER_KEY) first; the previous database has been restored."
	}
	if errors.Is(err, model.ErrBusy) {
		return "Another import, metadata or maintenance operation is active. Pause running operations and try again."
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "The database restore was interrupted or timed out. The previous database has been restored."
	}
	return "The database restore could not be completed. The previous database has been restored."
}

func respondBackupError(w http.ResponseWriter, err error) {
	var backupErr *store.BackupError
	if errors.As(err, &backupErr) {
		switch {
		case errors.Is(err, store.ErrBackupToolUnavailable):
			writeError(w, http.StatusServiceUnavailable, backupErr.Message)
		case errors.Is(err, store.ErrInvalidDatabaseArchive):
			writeError(w, http.StatusUnprocessableEntity, backupErr.Message)
		default:
			writeError(w, http.StatusUnprocessableEntity, backupErr.Message)
		}
		return
	}
	if errors.Is(err, store.ErrBackupToolUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "PostgreSQL backup tools are unavailable on this server.")
		return
	}
	if errors.Is(err, store.ErrInvalidDatabaseArchive) {
		writeError(w, http.StatusUnprocessableEntity, "The uploaded file is not a valid AIOSources database backup archive.")
		return
	}
	respondError(w, err)
}
