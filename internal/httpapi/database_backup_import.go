package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) importDatabaseBackup(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(databaseConfirmHeader) != databaseConfirmValue {
		writeError(w, http.StatusBadRequest, "Confirm that importing a backup replaces the entire database.")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/octet-stream" {
		writeError(w, http.StatusUnsupportedMediaType, "Upload the PostgreSQL custom archive (.dump) with Content-Type application/octet-stream.")
		return
	}
	tools := s.options.Store.DatabaseBackupTools(r.Context())
	if !tools.ImportAvailable {
		msg := tools.Reason
		if msg == "" {
			msg = "Database import is unavailable on this server."
		}
		writeError(w, http.StatusServiceUnavailable, msg)
		return
	}
	overview, err := s.options.Store.StorageOverview(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	if overview.Running > 0 {
		writeError(w, http.StatusConflict, "Pause running imports before importing a database backup.")
		return
	}
	if overview.Indexing {
		writeError(w, http.StatusConflict, "Wait for search index changes to finish before importing a database backup.")
		return
	}
	if s.options.AIOSources != nil && s.options.AIOSources.DatabaseMaintenanceBusy() {
		writeError(w, http.StatusConflict, "Wait for active metadata, identification or maintenance operations to finish before importing a database backup.")
		return
	}
	if !s.backup.reserveUpload() {
		writeError(w, http.StatusConflict, "Another database export or import is already in progress.")
		return
	}

	started := false
	stagedPath := ""
	defer func() {
		if !started {
			s.backup.cancelUpload()
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
		}
	}()

	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Minute))
	_ = controller.SetWriteDeadline(time.Time{})

	// Validate the PostgreSQL custom archive signature on the first 5 bytes
	// before creating any staging file on disk.
	var magic [5]byte
	if _, err := io.ReadFull(r.Body, magic[:]); err != nil {
		writeError(w, http.StatusBadRequest, "The uploaded file is empty or could not be read.")
		return
	}
	if !store.HasPGDumpMagic(magic[:]) {
		writeError(w, http.StatusBadRequest, "The selected file is not a PostgreSQL custom backup archive (.dump).")
		return
	}

	stagingDir, err := s.databaseStagingDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not prepare temporary backup storage.")
		return
	}
	if r.ContentLength > 0 {
		if avail, ok := availableDiskBytes(stagingDir); ok && avail < uint64(r.ContentLength)+databaseMinFreeMarginBytes {
			writeError(w, http.StatusInsufficientStorage, "Insufficient local disk space to stage the uploaded backup file.")
			return
		}
	}

	tempFile, err := os.CreateTemp(stagingDir, "restore-*.dump")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create temporary staging file for the backup.")
		return
	}
	stagedPath = tempFile.Name()
	_ = tempFile.Chmod(0o600)

	written, copyErr := copyBackupUpload(tempFile, magic[:], r.Body, controller)
	closeErr := tempFile.Close()
	if copyErr != nil {
		var writeErr *backupWriteError
		if errors.As(copyErr, &writeErr) {
			if errors.Is(writeErr, syscall.ENOSPC) {
				writeError(w, http.StatusInsufficientStorage, "Insufficient local disk space to stage the uploaded backup file.")
				return
			}
			writeError(w, http.StatusInternalServerError, "Could not save the uploaded backup file.")
			return
		}
		if errors.Is(copyErr, context.Canceled) || errors.Is(copyErr, context.DeadlineExceeded) {
			writeError(w, http.StatusRequestTimeout, "The backup upload was interrupted or timed out.")
			return
		}
		writeError(w, http.StatusBadRequest, "Could not receive the complete backup upload.")
		return
	}
	if closeErr != nil {
		writeError(w, http.StatusInternalServerError, "Could not save the uploaded backup file.")
		return
	}

	if err := s.options.Store.ValidateDatabaseArchive(r.Context(), stagedPath); err != nil {
		respondBackupError(w, err)
		return
	}

	sess := currentSession(r)
	record, err := s.options.Store.AdminSessionSnapshot(r.Context(), sess.id)
	if err != nil {
		respondError(w, err)
		return
	}
	snap := &restoreAuthSnapshot{
		tokenHash: slices.Clone(record.TokenHash),
		csrf:      sess.csrf,
		record:    record,
	}

	filename := sanitizeUploadedFilename(r.Header.Get(databaseFilenameHeader))
	restoreCtx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	restoreState, ok := s.backup.startRestore(filename, written, snap, cancel)
	if !ok {
		cancel()
		writeError(w, http.StatusServiceUnavailable, "The server is shutting down")
		return
	}
	started = true
	go s.runDatabaseRestore(restoreCtx, cancel, stagedPath, stagingDir, snap)

	exports, _ := s.backup.snapshot()
	writeJSON(w, http.StatusAccepted, model.DatabaseBackupStatus{
		Tools:         tools,
		ExportRunning: exports,
		Restore:       restoreState,
		Busy:          true,
	})
}

func (s *server) runDatabaseRestore(restoreCtx context.Context, cancel context.CancelFunc, stagedPath, stagingDir string, snap *restoreAuthSnapshot) {
	defer s.backup.wg.Done()
	defer cancel()
	defer func() { _ = os.Remove(stagedPath) }()

	var resumeJobs func(context.Context, bool)
	var resumeAIO func(context.Context, bool)
	restored := false
	finished := false
	finish := func(err error) {
		if finished {
			return
		}
		finished = true
		s.backup.finishRestore(err)
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("Database restore panicked", "panic_type", fmt.Sprintf("%T", recovered))
			finish(errors.New("database restore panicked"))
		}
		if s.backup.isSchemaSwapped() {
			// The rollback is waiting for a restart: background work must not
			// write to a schema that the next start removes.
			return
		}
		resumeCtx, resumeCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer resumeCancel()
		if resumeAIO != nil {
			resumeAIO(resumeCtx, restored)
		}
		if resumeJobs != nil {
			resumeJobs(resumeCtx, restored)
		}
		if s.policies != nil {
			s.policies.invalidate()
		}
		if restored {
			// These described the replaced database: its API key and its download links.
			if s.virustotal != nil {
				s.virustotal.ClearAuthError()
			}
			s.bundles.clearAll()
			s.options.Health.Refresh()
		}
	}()

	s.backup.setPhase("stopping")
	if s.options.Jobs != nil {
		pauseCtx, pauseCancel := context.WithTimeout(restoreCtx, 60*time.Second)
		var err error
		resumeJobs, err = s.options.Jobs.PauseForDatabaseMaintenance(pauseCtx)
		pauseCancel()
		if err != nil {
			finish(err)
			return
		}
	}
	if s.options.AIOSources != nil {
		pauseCtx, pauseCancel := context.WithTimeout(restoreCtx, 60*time.Second)
		var err error
		resumeAIO, err = s.options.AIOSources.PauseForDatabaseMaintenance(pauseCtx)
		pauseCancel()
		if err != nil {
			finish(err)
			return
		}
	}

	passwordHash := slices.Clone(s.auth.passwordHash)
	err := s.options.Store.RestoreDatabase(restoreCtx, stagedPath, stagingDir, store.RestoreCallbacks{
		OnPhase:         s.backup.setPhase,
		OnSchemaSwapped: s.backup.setSchemaSwapped,
		VerifyVault: func(ctx context.Context) error {
			if s.options.Vault == nil {
				return nil
			}
			return s.options.Vault.VerifyRestoredDatabase(ctx)
		},
		SyncAuth: func(ctx context.Context) error {
			return s.options.Store.SyncRestoredAdminAuth(ctx, passwordHash, &snap.record)
		},
	})
	if err != nil {
		finish(err)
		return
	}

	restored = true
	finish(nil)
}

type backupWriteError struct{ err error }

func (e *backupWriteError) Error() string { return e.err.Error() }
func (e *backupWriteError) Unwrap() error { return e.err }

func copyBackupUpload(dst *os.File, magic []byte, src io.Reader, controller *http.ResponseController) (int64, error) {
	if _, err := dst.Write(magic); err != nil {
		return 0, &backupWriteError{err: err}
	}
	total := int64(len(magic))
	buf := make([]byte, 64<<10)
	for {
		_ = controller.SetReadDeadline(time.Now().Add(5 * time.Minute))
		n, readErr := src.Read(buf)
		if n > 0 {
			written, writeErr := dst.Write(buf[:n])
			total += int64(written)
			if writeErr != nil {
				return total, &backupWriteError{err: writeErr}
			}
			if written != n {
				return total, &backupWriteError{err: io.ErrShortWrite}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}

func availableDiskBytes(dir string) (uint64, bool) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil || stat.Bsize <= 0 {
		return 0, false
	}
	return stat.Bavail * uint64(stat.Bsize), true
}
