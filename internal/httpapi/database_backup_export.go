package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) prepareDatabaseExport(w http.ResponseWriter, r *http.Request) {
	if s.backup.isRestoreActive() {
		writeError(w, http.StatusConflict, "Wait for the active database restore to finish before exporting.")
		return
	}
	tools := s.options.Store.DatabaseBackupTools(r.Context())
	if !tools.ExportAvailable {
		msg := tools.Reason
		if msg == "" {
			msg = "Database export is unavailable on this server."
		}
		writeError(w, http.StatusServiceUnavailable, msg)
		return
	}
	exports, _ := s.backup.snapshot()
	if exports >= maxConcurrentDatabaseExport {
		writeError(w, http.StatusConflict, "Another database export is already in progress. Wait for it to finish.")
		return
	}
	if s.options.Vault == nil {
		writeError(w, http.StatusServiceUnavailable, "Backup download tickets are unavailable.")
		return
	}
	filename := fmt.Sprintf("aiosources-backup-%s.dump", time.Now().UTC().Format("2006-01-02T15-04-05Z"))
	expires := time.Now().Add(databaseExportTicketTTL).Unix()
	ticketURL, validSeconds, err := s.sealDownloadTicket(databaseExportPurpose, "/api/settings/storage/database/export/", expires, databaseExportTicket{
		Session:  currentSession(r).id,
		Filename: filename,
		Expires:  expires,
	})
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		URL       string `json:"url"`
		Filename  string `json:"filename"`
		ExpiresIn int    `json:"expires_in"`
	}{ticketURL, filename, validSeconds})
}

func (s *server) downloadDatabaseExport(w http.ResponseWriter, r *http.Request) {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeError(w, http.StatusForbidden, "Cross-site backup download is not allowed")
		return
	}
	sess, err := s.auth.lookup(r)
	if errors.Is(err, store.ErrAuthentication) {
		writeError(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
		return
	}
	var ticket databaseExportTicket
	if s.options.Vault == nil || !s.openDownloadTicket(databaseExportPurpose, r.PathValue("ticket"), &ticket) {
		writeError(w, http.StatusForbidden, "Invalid or expired database export link. Start a new export.")
		return
	}
	if ticket.Session != sess.id || ticket.Expires <= time.Now().Unix() || !validBackupFilename(ticket.Filename) {
		writeError(w, http.StatusForbidden, "Invalid or expired database export link. Start a new export.")
		return
	}
	if !s.backup.reserveExport() {
		writeError(w, http.StatusConflict, "Another database backup or restore is already in progress.")
		return
	}
	defer s.backup.releaseExport()

	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})

	headersSent := false
	onHeader := func() error {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", ticket.Filename))
		allowSameOriginAttachmentFrame(w)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		headersSent = true
		return nil
	}
	dst := &streamingBackupWriter{w: w, controller: controller, chunkTimeout: 2 * time.Minute}
	err = s.options.Store.ExportDatabase(r.Context(), dst, onHeader)
	if err != nil {
		if !headersSent {
			respondBackupError(w, err)
			return
		}
		// Abort the chunked HTTP response cleanly so the browser marks the
		// download interrupted instead of saving a truncated archive.
		panic(http.ErrAbortHandler)
	}
	_ = controller.Flush()
	actCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.options.Store.Activity.RecordActivity(actCtx, "info", "storage.database_exported", "", "", "", nil)
}

type streamingBackupWriter struct {
	w            http.ResponseWriter
	controller   *http.ResponseController
	chunkTimeout time.Duration
}

func (s *streamingBackupWriter) Write(p []byte) (int, error) {
	_ = s.controller.SetWriteDeadline(time.Now().Add(s.chunkTimeout))
	n, err := s.w.Write(p)
	if err == nil {
		_ = s.controller.Flush()
	}
	return n, err
}
