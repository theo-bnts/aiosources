package httpapi

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/virustotal"
)

const (
	maxArchiveBundles        = 64
	catalogArchiveKeyPurpose = "catalog-archive-key-v1"
	streamedArchiveScanCode  = "streamed_archive"
	streamedArchiveScanMsg   = "Antivirus scanning is unavailable because the archive size is unknown. Select a single file to scan it."
)

type archiveBundle struct {
	Owner     string
	Service   string
	Account   string
	Filename  string
	Entries   []model.CatalogArchiveEntry
	Modified  time.Time // Keep ZIP bytes stable across downloads of the same ticket.
	Visitor   bool
	SealedKey []byte
	Expires   int64
}

func wipeArchiveBundle(bundle *archiveBundle) {
	if bundle == nil {
		return
	}
	clear(bundle.SealedKey)
	bundle.SealedKey = nil
	clear(bundle.Entries)
	bundle.Entries = nil
}

// archiveBundleStore keeps short-lived multi-file streaming archive manifests
// strictly in memory so download ticket URLs remain compact and neither
// provider links nor visitor credentials ever touch PostgreSQL or disk.
type archiveBundleStore struct {
	mu    sync.Mutex
	items map[string]*archiveBundle
}

func (st *archiveBundleStore) pruneLocked(now int64) {
	for id, bundle := range st.items {
		if bundle.Expires <= now {
			wipeArchiveBundle(bundle)
			delete(st.items, id)
		}
	}
}

func (st *archiveBundleStore) put(bundle archiveBundle, now int64) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(raw[:])
	stored := &archiveBundle{
		Owner:     bundle.Owner,
		Service:   bundle.Service,
		Account:   bundle.Account,
		Filename:  sanitizeArchiveFilename(bundle.Filename),
		Entries:   slices.Clone(bundle.Entries),
		Modified:  time.Unix(now, 0).UTC(),
		Visitor:   bundle.Visitor,
		SealedKey: slices.Clone(bundle.SealedKey),
		Expires:   bundle.Expires,
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.items == nil {
		st.items = map[string]*archiveBundle{}
	}
	st.pruneLocked(now)
	for len(st.items) >= maxArchiveBundles {
		oldestID := ""
		var oldestExp int64
		for existingID, existing := range st.items {
			if oldestID == "" || existing.Expires < oldestExp {
				oldestID = existingID
				oldestExp = existing.Expires
			}
		}
		if oldestID == "" {
			break
		}
		wipeArchiveBundle(st.items[oldestID])
		delete(st.items, oldestID)
	}
	st.items[id] = stored
	return id, nil
}

func (st *archiveBundleStore) get(id, owner, service string, now int64) (archiveBundle, bool) {
	if !validBundleID(id) {
		return archiveBundle{}, false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(now)
	bundle, ok := st.items[id]
	if !ok || bundle.Owner != owner || bundle.Service != service || bundle.Expires <= now {
		return archiveBundle{}, false
	}
	return archiveBundle{
		Owner:     bundle.Owner,
		Service:   bundle.Service,
		Account:   bundle.Account,
		Filename:  bundle.Filename,
		Entries:   slices.Clone(bundle.Entries),
		Modified:  bundle.Modified,
		Visitor:   bundle.Visitor,
		SealedKey: slices.Clone(bundle.SealedKey),
		Expires:   bundle.Expires,
	}, true
}

func (st *archiveBundleStore) clearAll() {
	st.mu.Lock()
	defer st.mu.Unlock()
	for id, bundle := range st.items {
		wipeArchiveBundle(bundle)
		delete(st.items, id)
	}
	st.items = nil
}

func validBundleID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func adminArchiveOwner(sessionID string) string {
	return "admin:" + sessionID
}

func visitorArchiveOwner(trusted *model.TrustedGrant, sessionID, audience string, generation int64) string {
	if trusted != nil {
		return "trusted:" + trusted.UserID + ":" + sessionID
	}
	return "public:" + audience + ":" + strconv.FormatInt(generation, 10)
}

func visitorNetworkActor(visitor *aiosource.PublicInstallation) model.NetworkActor {
	if visitor == nil {
		return model.NetworkActor{Role: model.NetworkAudienceAdmin}
	}
	if visitor.Trusted != nil {
		return model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: visitor.Trusted.UserID}
	}
	return model.NetworkActor{Role: model.NetworkAudiencePublic}
}

func archiveDirectDownloadReason(actor model.NetworkActor) string {
	if actor.Role == model.NetworkAudienceAdmin || actor.Role == "" {
		return "Archive downloads require server-relayed download routing. Route this service’s downloads through the server in Network settings, or choose a single file."
	}
	return "Archive downloads are unavailable for direct browser downloads. Choose a single file."
}

func archiveTooManyFilesReason() string {
	return fmt.Sprintf("This release has too many files to download as a single archive (maximum %d). Choose an individual file.", model.MaxCatalogArchiveFiles)
}

func (s *server) archiveServiceRelayAllowed(ctx context.Context, actor model.NetworkActor, service string) bool {
	if !model.IsDebridService(service) {
		return false
	}
	if service == "torbox" {
		return true
	}
	return s.downloadDeliveryMode(ctx, actor, service) == "relay"
}

func (s *server) archiveSupport(ctx context.Context, actor model.NetworkActor, service string, fileCount int) (bool, string) {
	if fileCount <= 1 || !model.IsDebridService(service) {
		return false, ""
	}
	if service == "torbox" {
		return true, ""
	}
	if s.downloadDeliveryMode(ctx, actor, service) == "direct" {
		return false, archiveDirectDownloadReason(actor)
	}
	if fileCount > model.MaxCatalogArchiveFiles {
		return false, archiveTooManyFilesReason()
	}
	return true, ""
}

func (s *server) annotateReleaseArchiveSupport(ctx context.Context, actor model.NetworkActor, items []model.CatalogRelease) {
	for i := range items {
		for j := range items[i].Services {
			svc := &items[i].Services[j]
			if svc.State == "cached" && svc.FileCount > 1 {
				svc.ArchiveAvailable, svc.ArchiveReason = s.archiveSupport(ctx, actor, svc.Service, svc.FileCount)
			}
		}
	}
}

func (s *server) annotateAvailabilityArchiveSupport(ctx context.Context, actor model.NetworkActor, updates []model.CatalogReleaseAvailability) {
	for i := range updates {
		svc := &updates[i].Service
		if svc.State == "cached" && svc.FileCount > 1 {
			svc.ArchiveAvailable, svc.ArchiveReason = s.archiveSupport(ctx, actor, svc.Service, svc.FileCount)
		}
	}
}

func archiveHeader(name string, modified time.Time) *zip.FileHeader {
	hdr := &zip.FileHeader{Name: name, Method: zip.Store, Modified: modified}
	hdr.SetMode(0o644)
	return hdr
}

type archiveByteCount int64

func (n *archiveByteCount) Write(p []byte) (int, error) {
	*n += archiveByteCount(len(p))
	return len(p), nil
}

// archiveScanSize measures only the ZIP metadata, without opening any files.
// With Store and below the scan limit, payloads add exactly their byte count
// and cannot trigger ZIP64. Above the limit the payload alone rules out a scan.
func archiveScanSize(entries []model.CatalogArchiveEntry) int64 {
	if len(entries) == 0 || len(entries) > model.MaxCatalogArchiveFiles {
		return 0
	}
	var total int64
	for _, entry := range entries {
		// Only a linkless placeholder is known to be empty. A remote
		// file with size zero may simply lack size metadata.
		if entry.Size < 0 || entry.Size > math.MaxInt64-total || (entry.Size == 0) != (entry.Link == "") {
			return 0
		}
		total += entry.Size
	}
	if total > model.VirusTotalMaxFileBytes {
		return total
	}
	var overhead archiveByteCount
	zw := zip.NewWriter(&overhead)
	modified := time.Now().UTC()
	for _, name := range sanitizeArchivePaths(entries) {
		if _, err := zw.CreateHeader(archiveHeader(name, modified)); err != nil {
			return 0
		}
	}
	if err := zw.Close(); err != nil {
		return 0
	}
	return total + int64(overhead)
}

func (s *server) evaluateArchiveScan(ctx context.Context, actor model.NetworkActor, mediaType string, size int64, direct bool) (model.VirusTotalEligibility, error) {
	// Generated ZIPs can differ by provider, selection and timestamp. Only the
	// hash of the actual stream can identify a cached report.
	eligibility, err := s.virustotal.Evaluate(ctx, actor, mediaType, size, "", direct)
	if err != nil || !eligibility.Allowed || direct {
		return eligibility, err
	}
	if size <= 0 {
		eligibility.Available = false
		eligibility.Code = streamedArchiveScanCode
		eligibility.Reason = streamedArchiveScanMsg
		eligibility.RetryAfterSeconds = 0
	} else if eligibility.Code == "file_too_large" {
		eligibility.Reason = fmt.Sprintf("Antivirus scanning is unavailable because the archive exceeds the %d MB limit. Select a single file to scan it.", eligibility.MaxBytes>>20)
	}
	return eligibility, nil
}

func (s *server) evaluateArchiveDownloadScan(ctx context.Context, actor model.NetworkActor, item *model.CatalogDownload) {
	item.Delivery = "relay"
	item.ReleaseKey = ""
	if s.virustotal == nil {
		return
	}
	item.Size = archiveScanSize(item.ArchiveEntries)
	eligibility, err := s.evaluateArchiveScan(ctx, actor, item.MediaType, item.Size, false)
	if err == nil && eligibility.Enabled && eligibility.Allowed {
		item.Scan = &eligibility
	}
}

func writeArchiveDirectConflict(w http.ResponseWriter, actor model.NetworkActor) {
	writeJSON(w, http.StatusConflict, map[string]string{
		"error": archiveDirectDownloadReason(actor),
		"code":  "direct_download",
	})
}

func (s *server) storeArchiveBundle(owner string, item *model.CatalogDownload, visitorKey string, visitor bool, expires int64) (string, error) {
	needsUnlock := false
	for _, entry := range item.ArchiveEntries {
		if entry.NeedsUnlock {
			needsUnlock = true
			break
		}
	}
	var sealedKey []byte
	if visitor && needsUnlock {
		if visitorKey == "" || s.options.Vault == nil {
			return "", aiosource.ErrAuth
		}
		rawKey := []byte(visitorKey)
		var err error
		sealedKey, err = s.options.Vault.Seal(catalogArchiveKeyPurpose, rawKey)
		clear(rawKey)
		if err != nil {
			return "", err
		}
	}
	defer clear(sealedKey)
	id, err := s.bundles.put(archiveBundle{
		Owner:     owner,
		Service:   item.Service,
		Account:   item.Account,
		Filename:  item.Filename,
		Entries:   item.ArchiveEntries,
		Visitor:   visitor,
		SealedKey: sealedKey,
		Expires:   expires,
	}, time.Now().Unix())
	clear(item.ArchiveEntries)
	item.ArchiveEntries = nil
	return id, err
}

func sanitizeArchiveFilename(raw string) string {
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"))
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "")
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		default:
			return r
		}
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ".")
	if name == "" || name == "." || name == "/" {
		name = "download"
	}
	if strings.HasSuffix(strings.ToLower(name), ".zip") {
		name = strings.TrimRight(strings.TrimSpace(name[:len(name)-4]), ".")
		if name == "" || name == "." {
			name = "download"
		}
	}
	const maxStemBytes = 200
	if len(name) > maxStemBytes {
		name = strings.TrimRight(strings.TrimSpace(truncateUTF8Bytes(name, maxStemBytes)), ".")
		if name == "" || name == "." {
			name = "download"
		}
	}
	return name + ".zip"
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func truncateUTF8Segment(segment string, maxBytes int) string {
	if len(segment) <= maxBytes {
		return segment
	}
	ext := path.Ext(segment)
	if len(ext) > 0 && len(ext) <= 32 && len(ext) < maxBytes-1 {
		stem := strings.TrimSpace(truncateUTF8Bytes(segment[:len(segment)-len(ext)], maxBytes-len(ext)))
		if stem != "" {
			return stem + ext
		}
	}
	out := strings.TrimSpace(truncateUTF8Bytes(segment, maxBytes))
	if out == "" {
		return "file"
	}
	return out
}

func sanitizeArchiveEntryPath(raw string) string {
	s := strings.ReplaceAll(raw, `\`, "/")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) >= 2 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' {
		s = s[2:]
	}
	parts := strings.Split(s, "/")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, part)
		part = strings.TrimSpace(part)
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if len(clean) > 0 {
				clean = clean[:len(clean)-1]
			}
			continue
		}
		clean = append(clean, truncateUTF8Segment(part, 240))
	}
	if len(clean) == 0 {
		return "file"
	}
	return strings.Join(clean, "/")
}

func withArchiveDuplicateSuffix(entryPath string, index int) string {
	dir, base := path.Split(entryPath)
	ext := path.Ext(base)
	stem := base[:len(base)-len(ext)]
	if stem == "" {
		stem = base
		ext = ""
	}
	suffix := fmt.Sprintf(" (%d)", index)
	maxBase := 240 - len(suffix)
	if len(stem)+len(ext) > maxBase {
		if len(ext) <= 32 && len(ext) < maxBase-1 {
			stem = strings.TrimSpace(truncateUTF8Bytes(stem, maxBase-len(ext)))
		} else {
			stem = strings.TrimSpace(truncateUTF8Bytes(stem+ext, maxBase))
			ext = ""
		}
		if stem == "" {
			stem = "file"
		}
	}
	return dir + stem + suffix + ext
}

// sanitizeArchivePaths produces Zip-Slip-safe relative paths and resolves
// case-insensitive file/file and file/directory collisions cleanly.
func sanitizeArchivePaths(entries []model.CatalogArchiveEntry) []string {
	out := make([]string, len(entries))
	usedFiles := make(map[string]bool, len(entries))
	usedDirs := make(map[string]bool)
	recordDirs := func(p string) {
		for idx := strings.IndexByte(p, '/'); idx >= 0; {
			usedDirs[strings.ToLower(p[:idx])] = true
			next := strings.IndexByte(p[idx+1:], '/')
			if next < 0 {
				break
			}
			idx += 1 + next
		}
	}
	// Pre-register directory components so an earlier file named "foo" does not
	// collide with a later nested path "foo/bar.bin".
	cleaned := make([]string, len(entries))
	for i, entry := range entries {
		p := sanitizeArchiveEntryPath(entry.Path)
		cleaned[i] = p
		recordDirs(p)
	}
	for i, base := range cleaned {
		candidate := base
		lower := strings.ToLower(candidate)
		for n := 2; usedFiles[lower] || usedDirs[lower]; n++ {
			candidate = withArchiveDuplicateSuffix(base, n)
			lower = strings.ToLower(candidate)
		}
		usedFiles[lower] = true
		out[i] = candidate
	}
	return out
}

// Feed the scanner only after the browser write succeeds. A scan failure
// must never be returned to the ZIP writer.
type archiveScanWriter struct {
	dst    io.Writer
	branch *virustotal.StreamBranch
}

func (w archiveScanWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if err == nil && n == len(p) {
		w.branch.Feed(p)
	}
	return n, err
}

func (s *server) deliverCatalogArchive(w http.ResponseWriter, r *http.Request, ticket catalogFileTicket, owner string, authorize func(context.Context) error) {
	scanRequested := r.Method == http.MethodGet && ticket.ScanID != "" && s.virustotal != nil
	if scanRequested {
		// A GET can fail before the first file opens. Do not leave a pending scan.
		defer s.virustotal.MarkUnavailable(ticket.ScanID, ticket.ScanOwner, "archive_unavailable", "Antivirus scanning could not start because the archive was unavailable.")
	}
	bundle, ok := s.bundles.get(ticket.BundleID, owner, ticket.Service, time.Now().Unix())
	if !ok || len(bundle.Entries) == 0 {
		respondError(w, model.ErrNotFound)
		return
	}
	defer wipeArchiveBundle(&bundle)
	actor := outbound.ActorFrom(r.Context())
	if actor.Role == "" {
		actor = model.NetworkActor{Role: model.NetworkAudienceAdmin}
	}
	if s.downloadDeliveryMode(r.Context(), actor, bundle.Service) == "direct" {
		writeArchiveDirectConflict(w, actor)
		return
	}
	if authorize != nil {
		if err := authorize(r.Context()); err != nil {
			respondError(w, err)
			return
		}
	}
	filename := sanitizeArchiveFilename(bundle.Filename)
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if disposition == "" {
		disposition = `attachment; filename="download.zip"`
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Disposition", disposition)
		allowSameOriginAttachmentFrame(w)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		return
	}
	select {
	case s.files <- struct{}{}:
		defer func() { <-s.files }()
	default:
		respondError(w, model.ErrBusy)
		return
	}
	hours, err := s.options.Store.RuntimeValue(r.Context(), "downloads", "duration_hours")
	if err != nil {
		respondError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(outbound.WithActor(r.Context(), actor), time.Duration(hours)*time.Hour)
	defer cancel()

	openEntry := func(entry model.CatalogArchiveEntry) (*http.Response, error) {
		targetURL := entry.Link
		if entry.NeedsUnlock {
			if s.options.AIOSource == nil {
				return nil, aiosource.ErrInvalidResponse
			}
			var key string
			if bundle.Visitor {
				if s.options.Vault == nil || len(bundle.SealedKey) == 0 {
					return nil, model.ErrNotFound
				}
				rawKey, err := s.options.Vault.Open(catalogArchiveKeyPurpose, bundle.SealedKey)
				if err != nil {
					return nil, model.ErrNotFound
				}
				key = string(rawKey)
				clear(rawKey)
			} else {
				var err error
				key, err = s.options.AIOSource.AdminServiceKey(ctx, bundle.Service, bundle.Account)
				if err != nil {
					if errors.Is(err, model.ErrConflict) {
						return nil, model.ErrNotFound
					}
					return nil, err
				}
			}
			unlocked, err := s.options.AIOSource.UnlockArchiveEntry(ctx, bundle.Service, key, entry.Link)
			key = ""
			if err != nil {
				return nil, err
			}
			targetURL = unlocked
		}
		if !validCatalogFileURL(targetURL) {
			return nil, aiosource.ErrInvalidResponse
		}
		reqCtx := outbound.WithTarget(ctx, "download:"+bundle.Service)
		request, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, aiosource.ErrInvalidResponse
		}
		request.Header.Set("Accept-Encoding", "identity")
		response, err := s.fileClient.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, aiosource.ErrInvalidResponse
		}
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
				return nil, model.ErrNotFound
			}
			return nil, aiosource.ErrInvalidResponse
		}
		return response, nil
	}

	firstRemote := -1
	for i, entry := range bundle.Entries {
		if entry.Link != "" {
			firstRemote = i
			break
		}
	}
	var firstResp *http.Response
	if firstRemote >= 0 {
		firstResp, err = openEntry(bundle.Entries[firstRemote])
		if err != nil {
			respondError(w, err)
			return
		}
		defer func() {
			if firstResp != nil {
				_ = firstResp.Body.Close()
			}
		}()
	}
	if authorize != nil {
		if err := authorize(ctx); err != nil {
			respondError(w, err)
			return
		}
	}
	deadline, _ := ctx.Deadline()
	controller := http.NewResponseController(w)
	if err = controller.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		respondError(w, err)
		return
	}
	w.Header().Set("Content-Disposition", disposition)
	allowSameOriginAttachmentFrame(w)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	entryPaths := sanitizeArchivePaths(bundle.Entries)
	var dst io.Writer = w
	var branch *virustotal.StreamBranch
	if scanRequested && firstResp != nil && firstResp.ContentLength >= 0 && firstResp.ContentLength != bundle.Entries[firstRemote].Size {
		// Avoid spending upload quota if the first response already contradicts the manifest.
		s.virustotal.MarkUnavailable(ticket.ScanID, ticket.ScanOwner, "size_mismatch", "Antivirus scanning is unavailable because the archive size changed.")
	} else if scanRequested {
		branch = s.virustotal.Attach(ctx, ticket.ScanID, ticket.ScanOwner, filename, ticket.Size)
		if branch != nil {
			defer branch.Abort(context.Canceled) // no-op after Finish
			dst = archiveScanWriter{dst: w, branch: branch}
		}
	}
	zw := zip.NewWriter(dst)
	bufPtr := fileCopyBufPool.Get().(*[]byte)
	defer fileCopyBufPool.Put(bufPtr)
	buf := *bufPtr

	writeEntry := func(i int, entry model.CatalogArchiveEntry) error {
		if i > 0 && authorize != nil {
			if err := authorize(ctx); err != nil {
				return err
			}
		}
		var resp *http.Response
		if i == firstRemote {
			resp = firstResp
			firstResp = nil
		} else if entry.Link != "" {
			var err error
			resp, err = openEntry(entry)
			if err != nil {
				return err
			}
		}
		if resp != nil {
			defer resp.Body.Close()
			if resp.ContentLength >= 0 && resp.ContentLength != entry.Size {
				branch.Abort(io.ErrUnexpectedEOF)
			}
		}
		ew, err := zw.CreateHeader(archiveHeader(entryPaths[i], bundle.Modified))
		if err != nil {
			return err
		}
		if resp == nil {
			return nil
		}
		written, err := io.CopyBuffer(ew, resp.Body, buf)
		if err != nil {
			return err
		}
		if written != entry.Size {
			branch.Abort(io.ErrUnexpectedEOF)
		}
		if resp.ContentLength >= 0 && written != resp.ContentLength {
			return io.ErrUnexpectedEOF
		}
		return nil
	}

	for i, entry := range bundle.Entries {
		if err := writeEntry(i, entry); err != nil {
			// Abort the chunked HTTP response without writing the central directory
			// so the browser marks the archive download interrupted instead of
			// saving a truncated or incomplete .zip file.
			panic(http.ErrAbortHandler)
		}
	}
	if err := zw.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
	branch.Finish()
	_ = controller.Flush()
}
