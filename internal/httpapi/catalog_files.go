package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/virustotal"
)

const catalogFilePurpose = "catalog-browser-download-v1"

func (s *server) downloadTicketExpiry(ctx context.Context) (int64, error) {
	minutes, err := s.options.Store.Runtime.RuntimeValue(ctx, "downloads", "ticket_minutes")
	return time.Now().Add(time.Duration(minutes) * time.Minute).Unix(), err
}

type catalogFileTicket struct {
	Service    string `json:"service,omitempty"`
	URL        string `json:"url,omitempty"`
	BundleID   string `json:"bundle_id,omitempty"`
	Filename   string `json:"filename,omitempty"`
	Size       int64  `json:"size,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	ReleaseKey string `json:"release_key,omitempty"`
	ScanID     string `json:"scan_id,omitempty"`
	ScanOwner  string `json:"scan_owner,omitempty"`
	Session    string `json:"session"`
	Expires    int64  `json:"expires"`
}

func (s *server) writeCatalogDownload(w http.ResponseWriter, r *http.Request, item model.CatalogDownload, err error) {
	actor := outbound.ActorFrom(r.Context())
	if actor.Role == "" {
		actor = model.NetworkActor{Role: model.NetworkAudienceAdmin}
	}
	if errors.Is(err, debrid.ErrPending) {
		if len(item.Files) > 1 {
			item.ArchiveAvailable, item.ArchiveReason = s.archiveSupport(r.Context(), actor, item.Service, len(item.Files))
		}
		w.Header().Set("Retry-After", "15")
		writeJSON(w, http.StatusAccepted, item)
		return
	}
	if err != nil {
		clear(item.ArchiveEntries)
		item.ArchiveEntries = nil
		respondError(w, err)
		return
	}
	// The browser receives only a short-lived, session-bound attachment URL.
	// Provider URLs, archive entries and file contents are never saved to PostgreSQL or disk.
	if len(item.ArchiveEntries) > 0 {
		if !model.IsDebridService(item.Service) {
			clear(item.ArchiveEntries)
			item.ArchiveEntries = nil
			respondError(w, outbound.ErrInvalidResponse)
			return
		}
		if s.downloadDeliveryMode(r.Context(), actor, item.Service) == "direct" {
			clear(item.ArchiveEntries)
			item.ArchiveEntries = nil
			writeArchiveDirectConflict(w, actor)
			return
		}
		expires, e := s.downloadTicketExpiry(r.Context())
		if e != nil {
			clear(item.ArchiveEntries)
			item.ArchiveEntries = nil
			respondError(w, e)
			return
		}
		sessionID := currentSession(r).id
		s.evaluateArchiveDownloadScan(r.Context(), actor, &item)
		bundleID, e := s.storeArchiveBundle(adminArchiveOwner(sessionID), &item, "", false, expires)
		if e != nil {
			respondError(w, e)
			return
		}
		item.URL, item.URLValidSeconds, e = s.sealDownloadTicket(catalogFilePurpose, "/api/catalog-downloads/", expires, catalogFileTicket{
			Service:    item.Service,
			BundleID:   bundleID,
			Filename:   item.Filename,
			Size:       item.Size,
			MediaType:  item.MediaType,
			ReleaseKey: item.ReleaseKey,
			Session:    sessionID,
			Expires:    expires,
		})
		if e != nil {
			respondError(w, e)
			return
		}
		writeJSON(w, http.StatusOK, item)
		return
	}
	if item.URL != "" {
		if !validCatalogFileURL(item.URL) {
			respondError(w, outbound.ErrInvalidResponse)
			return
		}
		expires, e := s.downloadTicketExpiry(r.Context())
		if e != nil {
			respondError(w, e)
			return
		}
		s.evaluateDownloadScan(r.Context(), actor, &item)
		item.URL, item.URLValidSeconds, e = s.sealDownloadTicket(catalogFilePurpose, "/api/catalog-downloads/", expires, catalogFileTicket{
			Service:    item.Service,
			URL:        item.URL,
			Filename:   item.Filename,
			Size:       item.Size,
			MediaType:  item.MediaType,
			ReleaseKey: item.ReleaseKey,
			Session:    currentSession(r).id,
			Expires:    expires,
		})
		if e != nil {
			respondError(w, e)
			return
		}
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) sealDownloadTicket(purpose, pathPrefix string, expires int64, ticket any) (string, int, error) {
	data, err := json.Marshal(ticket)
	if err != nil {
		return "", 0, err
	}
	sealed, err := s.options.Vault.Seal(purpose, data)
	clear(data)
	if err != nil {
		return "", 0, err
	}
	return pathPrefix + base64.RawURLEncoding.EncodeToString(sealed), max(0, int(expires-time.Now().Unix())), nil
}

func (s *server) openDownloadTicket(purpose, token string, destination any) bool {
	if len(token) < 32 || len(token) > 14000 || strings.Contains(token, "~") {
		return false
	}
	ciphertext, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return false
	}
	data, err := s.options.Vault.Open(purpose, ciphertext)
	if err != nil {
		return false
	}
	defer clear(data)
	return json.Unmarshal(data, destination) == nil
}

func validTicketExpiry(expires, now int64) bool {
	return expires > now && expires <= now+model.MaxDownloadTicketMinutes*60
}

func validDownloadTicket(url string, expires, now int64) bool {
	return validTicketExpiry(expires, now) && validCatalogFileURL(url)
}

func validArchiveTicket(bundleID string, expires, now int64) bool {
	return validTicketExpiry(expires, now) && validBundleID(bundleID)
}

func validCatalogFileTicket(rawURL, bundleID string, expires, now int64) bool {
	if bundleID != "" {
		return rawURL == "" && validArchiveTicket(bundleID, expires, now)
	}
	return validDownloadTicket(rawURL, expires, now)
}

func (s *server) operationDownload(w http.ResponseWriter, r *http.Request) {
	var input struct {
		File     string `json:"file"`
		AllFiles *bool  `json:"all_files"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &input) {
		return
	}
	if input.File != "" && input.AllFiles != nil && *input.AllFiles {
		respondError(w, model.ErrInvalid)
		return
	}
	if input.AllFiles != nil && *input.AllFiles && s.options.Store != nil {
		if saved, err := s.options.Store.Operations.OperationDownload(r.Context(), r.PathValue("id")); err == nil {
			actor := model.NetworkActor{Role: model.NetworkAudienceAdmin}
			if model.IsDebridService(saved.Input.Service) && !s.archiveServiceRelayAllowed(r.Context(), actor, saved.Input.Service) {
				writeArchiveDirectConflict(w, actor)
				return
			}
		}
	}
	item, err := s.options.AIOSources.Catalog.CheckOperationDownloadSelection(r.Context(), r.PathValue("id"), input.File, input.AllFiles)
	s.writeCatalogDownload(w, r, item, err)
}

func validCatalogFileURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 8192 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && (u.Port() == "" || u.Port() == "443") && !strings.ContainsAny(u.Host, "\\%")
}

var fileCopyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 32<<10)
		return &buf
	},
}

// Pin public addresses at connection time, including redirects. Never send
// administrator cookies, API keys or proxy credentials to a file host.
func catalogFileAddressAllowed(ip netip.Addr) bool {
	return outbound.AllowPublicIP(ip)
}
func newCatalogFileClient() *http.Client {
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("invalid file destination")
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, errors.New("file destination unavailable")
		}
		for _, ip := range ips {
			if !catalogFileAddressAllowed(ip) {
				return nil, errors.New("file destination not permitted")
			}
		}
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		for _, ip := range ips {
			conn, err := outbound.Dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port), d.DialContext)
			if err == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return nil, errors.New("file destination unavailable")
	}
	transport := &http.Transport{DialContext: dial, ForceAttemptHTTP2: true, MaxIdleConns: 8, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 64 << 10, DisableCompression: true}
	return &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Signed URLs can carry authorization in the query or path.
		req.Header.Del("Referer")
		if len(via) >= 5 || !validCatalogFileURL(req.URL.String()) {
			return errors.New("file redirect not permitted")
		}
		return nil
	}}
}

func (s *server) catalogFile(w http.ResponseWriter, r *http.Request) {
	var ticket catalogFileTicket
	now := time.Now().Unix()
	sessionID := currentSession(r).id
	if !s.openDownloadTicket(catalogFilePurpose, r.PathValue("token"), &ticket) || (ticket.Service != "" && !model.IsDebridService(ticket.Service)) || (ticket.BundleID != "" && !model.IsDebridService(ticket.Service)) || ticket.Session != sessionID || !validCatalogFileTicket(ticket.URL, ticket.BundleID, ticket.Expires, now) {
		respondError(w, model.ErrNotFound)
		return
	}
	var authorize func(context.Context) error
	if s.auth != nil {
		authorize = func(ctx context.Context) error {
			current, err := s.auth.lookup(r.WithContext(ctx))
			if errors.Is(err, store.ErrAuthentication) || (err == nil && current.id != sessionID) {
				return model.ErrNotFound
			}
			return err
		}
	}
	if ticket.BundleID != "" {
		s.deliverCatalogArchive(w, r, ticket, adminArchiveOwner(sessionID), authorize)
		return
	}
	s.deliverCatalogFile(w, r, ticket, authorize)
}

func (s *server) deliverCatalogFile(w http.ResponseWriter, r *http.Request, ticket catalogFileTicket, authorize func(context.Context) error) {
	actor := outbound.ActorFrom(r.Context())
	if ticket.Service != "" && s.downloadDeliveryMode(r.Context(), actor, ticket.Service) == "direct" {
		if authorize != nil {
			if err := authorize(r.Context()); err != nil {
				respondError(w, err)
				return
			}
		}
		if ticket.ScanID != "" && s.virustotal != nil {
			s.virustotal.MarkUnavailable(ticket.ScanID, ticket.ScanOwner, "direct_download", "Unavailable for direct browser downloads.")
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		allowSameOriginAttachmentFrame(w)
		http.Redirect(w, r, ticket.URL, http.StatusTemporaryRedirect)
		return
	}
	select {
	case s.files <- struct{}{}:
		defer func() { <-s.files }()
	default:
		if ticket.ScanID != "" && s.virustotal != nil {
			s.virustotal.MarkUnavailable(ticket.ScanID, ticket.ScanOwner, "busy", "Server download capacity reached.")
		}
		respondError(w, errTransferCapacity)
		return
	}
	scanRequested := r.Method == http.MethodGet && ticket.ScanID != "" && s.virustotal != nil
	scanAttached := false
	defer func() {
		if scanRequested && !scanAttached {
			s.virustotal.MarkUnavailable(ticket.ScanID, ticket.ScanOwner, "download_failed", "The file download failed before antivirus scanning could start.")
		}
	}()
	hours, err := s.options.Store.Runtime.RuntimeValue(r.Context(), "downloads", "duration_hours")
	if err != nil {
		respondError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(hours)*time.Hour)
	defer cancel()
	if ticket.Service != "" {
		ctx = outbound.WithTarget(ctx, "download:"+ticket.Service)
	}
	response, err := s.openFile(ctx, r, ticket.URL)
	if err != nil {
		respondError(w, err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		writeRangeNotSatisfiable(w, response)
		return
	}
	if authorize != nil {
		if err := authorize(ctx); err != nil {
			respondError(w, err)
			return
		}
	}
	deadline, _ := ctx.Deadline()
	if err = http.NewResponseController(w).SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		respondError(w, err)
		return
	}
	filename := "download"
	if _, values, e := mime.ParseMediaType(response.Header.Get("Content-Disposition")); e == nil && values["filename"] != "" {
		filename = values["filename"]
	} else if u, e := url.Parse(ticket.URL); e == nil {
		filename = path.Base(u.Path)
	}
	filename = path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if !utf8.ValidString(filename) {
		filename = "download"
	} else {
		filename = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, filename)
	}
	if filename == "." || filename == "/" || filename == "" || len(filename) > 255 {
		filename = "download"
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if disposition == "" {
		disposition = `attachment; filename="download"`
	}
	w.Header().Set("Content-Disposition", disposition)
	allowSameOriginAttachmentFrame(w)
	w.Header().Set("Content-Type", "application/octet-stream")
	contentLength := setFileHeaders(w, response)
	var scanBranch *virustotal.StreamBranch
	if r.Method == http.MethodGet && response.StatusCode == http.StatusOK && ticket.ScanID != "" && s.virustotal != nil {
		scanAttached = true
		scanBranch = s.virustotal.Attach(ctx, ticket.ScanID, ticket.ScanOwner, filename, contentLength)
	} else if response.StatusCode != http.StatusOK {
		scanAttached = true
	}
	w.WriteHeader(response.StatusCode)
	if r.Method != http.MethodHead {
		copyFileBody(w, response.Body, scanBranch)
	}
}

// Browser downloads and player requests share the same guarded client. Build a
// fresh request so client cookies, authorization and installation URLs stay local.
// A range past the end of the file is an answer to pass on, not a failure.
func (s *server) openFile(ctx context.Context, r *http.Request, link string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, r.Method, link, nil)
	if err != nil {
		return nil, outbound.ErrInvalidResponse
	}
	request.Header.Set("Accept-Encoding", "identity")
	// Support resume and seeking without buffering the file in memory.
	if value := r.Header.Get("Range"); value != "" {
		request.Header.Set("Range", value)
	}
	if value := r.Header.Get("If-Range"); value != "" {
		request.Header.Set("If-Range", value)
	}
	response, err := s.fileClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, outbound.ErrInvalidResponse
	}
	switch response.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
		return response, nil
	}
	response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
		return nil, debrid.NewError("not_found", "")
	}
	return nil, debrid.ItemFailure(outbound.ErrInvalidResponse)
}

func writeRangeNotSatisfiable(w http.ResponseWriter, response *http.Response) {
	w.Header().Set("Content-Range", response.Header.Get("Content-Range"))
	w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
}

func setFileHeaders(w http.ResponseWriter, response *http.Response) int64 {
	if response.StatusCode == http.StatusPartialContent {
		if kind, params, e := mime.ParseMediaType(response.Header.Get("Content-Type")); e == nil && kind == "multipart/byteranges" && params["boundary"] != "" {
			if formatted := mime.FormatMediaType("multipart/byteranges", map[string]string{"boundary": params["boundary"]}); formatted != "" {
				w.Header().Set("Content-Type", formatted)
			}
		}
	}
	contentLength := int64(-1)
	if n, e := strconv.ParseInt(response.Header.Get("Content-Length"), 10, 64); e == nil && n >= 0 {
		contentLength = n
		w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	}
	for _, key := range []string{"Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if value := response.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	return contentLength
}

func copyFileBody(w http.ResponseWriter, body io.Reader, scanBranch *virustotal.StreamBranch) {
	bufPtr := fileCopyBufPool.Get().(*[]byte)
	defer fileCopyBufPool.Put(bufPtr)
	buf := *bufPtr
	for {
		nr, rErr := body.Read(buf)
		if nr > 0 {
			chunk := buf[:nr]
			nw, wErr := w.Write(chunk)
			if wErr != nil || nw != nr {
				if scanBranch != nil {
					scanBranch.Abort(context.Canceled)
				}
				return
			}
			if scanBranch != nil {
				scanBranch.Feed(chunk)
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				if scanBranch != nil {
					scanBranch.Finish()
				}
				return
			}
			if scanBranch != nil {
				scanBranch.Abort(rErr)
			}
			// Abort truncated responses cleanly instead of completing chunked output.
			panic(http.ErrAbortHandler)
		}
	}
}
