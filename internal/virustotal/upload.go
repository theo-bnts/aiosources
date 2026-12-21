package virustotal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

var branchChunkPool = sync.Pool{
	New: func() any {
		buf := make([]byte, branchChunkSize)
		return &buf
	},
}

type queuedChunk struct {
	bufPtr *[]byte
	n      int
}

// StreamBranch accepts file bytes concurrently with the browser download.
// Errors or slowness inside VirusTotal strictly detach the branch and never
// surface as errors to the download stream.
type StreamBranch struct {
	ch        chan queuedChunk
	dead      chan struct{}
	deadOnce  sync.Once
	closeOnce sync.Once
	timeout   time.Duration
	expected  int64
	fed       int64
	abortErr  atomic.Value
	onAbort   func(error)
	onTimeout func()
}

type errBox struct{ err error }

func (b *StreamBranch) kill(err error) {
	if err != nil {
		b.abortErr.CompareAndSwap(nil, errBox{err: err})
	}
	b.deadOnce.Do(func() {
		close(b.dead)
	})
}

func (b *StreamBranch) loadAbortErr() error {
	if stored := b.abortErr.Load(); stored != nil {
		return stored.(errBox).err
	}
	return nil
}

func (b *StreamBranch) isDead() bool {
	select {
	case <-b.dead:
		return true
	default:
		return false
	}
}

// Feed copies bytes into the bounded async queue for VirusTotal.
func (b *StreamBranch) Feed(p []byte) {
	if b == nil || len(p) == 0 || b.isDead() {
		return
	}
	if int64(len(p)) > b.expected-b.fed {
		b.Abort(io.ErrUnexpectedEOF)
		return
	}
	b.fed += int64(len(p))
	for len(p) > 0 {
		if b.isDead() {
			return
		}
		ptr := branchChunkPool.Get().(*[]byte)
		buf := *ptr
		n := copy(buf, p)
		p = p[n:]
		select {
		case b.ch <- queuedChunk{bufPtr: ptr, n: n}:
		case <-b.dead:
			branchChunkPool.Put(ptr)
			return
		default:
			timer := time.NewTimer(b.timeout)
			select {
			case b.ch <- queuedChunk{bufPtr: ptr, n: n}:
				timer.Stop()
			case <-b.dead:
				timer.Stop()
				branchChunkPool.Put(ptr)
				return
			case <-timer.C:
				branchChunkPool.Put(ptr)
				b.kill(errors.New("VirusTotal upload timed out"))
				if b.onTimeout != nil {
					b.onTimeout()
				}
				return
			}
		}
	}
}

// Finish closes the stream after the browser download finishes delivering all bytes.
func (b *StreamBranch) Finish() {
	if b == nil {
		return
	}
	b.closeOnce.Do(func() {
		if b.fed != b.expected {
			b.kill(io.ErrUnexpectedEOF)
			if b.onAbort != nil {
				b.onAbort(io.ErrUnexpectedEOF)
			}
		}
		close(b.ch)
	})
}

// Abort terminates the VirusTotal upload early (for example, if the browser disconnects).
func (b *StreamBranch) Abort(err error) {
	if b == nil {
		return
	}
	if err == nil {
		err = context.Canceled
	}
	b.closeOnce.Do(func() {
		b.kill(err)
		if b.onAbort != nil {
			b.onAbort(err)
		}
		close(b.ch)
	})
}

// Attach connects a pending scan to a live HTTP 200 GET download stream.
// Returning nil means the browser download should continue normally without teeing.
func (m *Manager) Attach(reqCtx context.Context, scanID, ownerKey, filename string, contentLength int64) *StreamBranch {
	if m == nil || scanID == "" {
		return nil
	}
	safeName := sanitizeScanFilename(filename)
	m.mu.Lock()
	entry, ok := m.scans[scanID]
	if !ok || (ownerKey != "" && entry.ownerKey != ownerKey) || entry.attached || entry.scan.Status != "pending" {
		m.mu.Unlock()
		return nil
	}
	entry.attached = true
	if safeName != "" {
		entry.scan.Filename = safeName
	}
	if contentLength > 0 {
		entry.scan.FileSize = contentLength
	}
	releaseKey := entry.releaseKey
	forceRescan := entry.forceRescan
	m.mu.Unlock()

	settings, err := m.store.VirusTotalSettingsCached(reqCtx)
	if err != nil || !settings.Enabled || settings.APIKeySecret == "" {
		m.finishScan(scanID, "unavailable", "disabled", "VirusTotal scanning is not currently configured.", nil)
		return nil
	}
	if contentLength <= 0 {
		m.finishScan(scanID, "unavailable", "unknown_size", "File size was not reported by the upstream host.", nil)
		return nil
	}
	if contentLength > settings.MaxFileBytes() {
		m.finishScan(scanID, "unavailable", "file_too_large", fmt.Sprintf("File exceeds the %d MB VirusTotal limit.", settings.MaxFileMiB), nil)
		return nil
	}
	apiKey, err := m.secrets(reqCtx, settings.APIKeySecret)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		m.finishScan(scanID, "failed", "no_api_key", "Could not read the VirusTotal API key secret.", nil)
		return nil
	}
	apiKey = strings.TrimSpace(apiKey)

	select {
	case m.slots <- struct{}{}:
	default:
		m.finishScan(scanID, "unavailable", "busy", "Maximum concurrent VirusTotal scans reached.", nil)
		return nil
	}
	releaseSlot := func() { <-m.slots }

	// Re-check persisted quota right before committing upstream calls.
	now := m.now()
	daily, monthly, cooldownUntil, cooldownReason, _, err := m.store.VirusTotalQuotaUsage(reqCtx, now)
	if err != nil {
		releaseSlot()
		m.finishScan(scanID, "failed", "storage_error", "Could not check VirusTotal quota.", nil)
		return nil
	}
	if cooldownUntil != nil && cooldownUntil.After(now) {
		releaseSlot()
		msg := cooldownReason
		if msg == "" {
			msg = "VirusTotal rate limit is active."
		}
		m.finishScan(scanID, "unavailable", "rate_limited", msg, nil)
		return nil
	}
	needed := requiredRequestsForSize(contentLength, m.directUploadLimit())
	if (settings.DailyLimit > 0 && daily+needed > settings.DailyLimit) || (settings.MonthlyLimit > 0 && monthly+needed > settings.MonthlyLimit) {
		releaseSlot()
		m.finishScan(scanID, "unavailable", "quota_exceeded", "VirusTotal API quota reached.", nil)
		return nil
	}

	uploadURL := m.baseURL() + "/files"
	if contentLength > m.directUploadLimit() {
		if ok, wait := m.reserveMinuteSlot(m.now(), settings.RequestsPerMinute); !ok {
			releaseSlot()
			m.finishScan(scanID, "unavailable", "rate_limited", fmt.Sprintf("Per-minute VirusTotal limit reached. Try again in %ds.", int((wait+time.Second-1)/time.Second)), nil)
			return nil
		}
		urlCtx, cancel := context.WithTimeout(reqCtx, 15*time.Second)
		largeURL, code, msg := m.fetchUploadURL(urlCtx, apiKey)
		cancel()
		if largeURL == "" {
			releaseSlot()
			status := "failed"
			if code == "rate_limited" || code == "quota_exceeded" {
				status = "unavailable"
			}
			m.finishScan(scanID, status, code, msg, nil)
			return nil
		}
		uploadURL = largeURL
	}

	// Reserve minute slot for the upload POST itself.
	if ok, wait := m.reserveMinuteSlot(m.now(), settings.RequestsPerMinute); !ok {
		releaseSlot()
		m.finishScan(scanID, "unavailable", "rate_limited", fmt.Sprintf("Per-minute VirusTotal limit reached. Try again in %ds.", int((wait+time.Second-1)/time.Second)), nil)
		return nil
	}

	headerBytes, footerBytes, contentType, err := buildMultipartEnvelope(safeName)
	if err != nil {
		releaseSlot()
		m.finishScan(scanID, "failed", "upload_error", "Could not prepare file upload.", nil)
		return nil
	}
	totalContentLength := int64(len(headerBytes)) + contentLength + int64(len(footerBytes))

	uploadCtx, uploadCancel := context.WithTimeout(m.baseCtx, 30*time.Minute)
	pipeReader, pipeWriter := io.Pipe()
	shaCh := make(chan string, 1)
	branch := &StreamBranch{
		ch:       make(chan queuedChunk, branchQueueDepth),
		dead:     make(chan struct{}),
		timeout:  m.writeTimeout(),
		expected: contentLength,
		onAbort: func(abortErr error) {
			if errors.Is(abortErr, io.ErrUnexpectedEOF) {
				m.finishScan(scanID, "failed", "size_mismatch", "Antivirus scanning stopped because the file size differed from the expected size.", nil)
			}
			uploadCancel()
			_ = pipeWriter.CloseWithError(abortErr)
		},
		onTimeout: func() {
			m.finishScan(scanID, "failed", "upload_timeout", "VirusTotal upload stalled; your download continued unaffected.", nil)
			uploadCancel()
			_ = pipeWriter.CloseWithError(errors.New("VirusTotal upload timed out"))
		},
	}

	m.updateScan(scanID, func(s *model.VirusTotalScan) {
		s.Status = "uploading"
		s.FileSize = contentLength
		s.BytesUploaded = 0
	})

	m.wg.Add(2)

	// Goroutine 1: drain bounded channel into multipart io.Pipe and hash bytes in-flight.
	go func() {
		defer m.wg.Done()
		var pipeErr error
		sumHex := ""
		defer func() {
			if value := recover(); value != nil {
				slog.Error("VirusTotal worker panic", "worker", "pipe", "panic_type", fmt.Sprintf("%T", value))
				pipeErr = errors.New("VirusTotal upload failed unexpectedly")
				branch.kill(pipeErr)
			}
			shaCh <- sumHex
			close(shaCh)
			if pipeErr != nil {
				_ = pipeWriter.CloseWithError(pipeErr)
			} else {
				_ = pipeWriter.Close()
			}
			// Drain any remaining chunks back into the pool.
			for chunk := range branch.ch {
				branchChunkPool.Put(chunk.bufPtr)
			}
		}()

		if _, err := pipeWriter.Write(headerBytes); err != nil {
			pipeErr = err
			branch.kill(err)
			return
		}
		hasher := sha256.New()
		var sent int64
		var lastReport time.Time
		for chunk := range branch.ch {
			data := (*chunk.bufPtr)[:chunk.n]
			_, _ = hasher.Write(data)
			_, err := pipeWriter.Write(data)
			branchChunkPool.Put(chunk.bufPtr)
			if err != nil {
				pipeErr = err
				branch.kill(err)
				return
			}
			sent += int64(chunk.n)
			now := m.now()
			if sent == contentLength || now.Sub(lastReport) >= 250*time.Millisecond {
				lastReport = now
				current := sent
				m.updateScan(scanID, func(s *model.VirusTotalScan) {
					if s.Status == "uploading" {
						s.BytesUploaded = current
					}
				})
			}
		}
		if stored := branch.loadAbortErr(); stored != nil {
			pipeErr = stored
			return
		}
		if sent != contentLength {
			pipeErr = io.ErrUnexpectedEOF
			branch.kill(pipeErr)
			return
		}
		if _, err := pipeWriter.Write(footerBytes); err != nil {
			pipeErr = err
			branch.kill(err)
			return
		}
		sumHex = hex.EncodeToString(hasher.Sum(nil))
	}()

	// Goroutine 2: execute streaming POST to VirusTotal, then poll analysis verdict.
	go func() {
		defer m.wg.Done()
		defer uploadCancel()
		defer releaseSlot()
		defer func() {
			if value := recover(); value != nil {
				slog.Error("VirusTotal worker panic", "worker", "upload", "panic_type", fmt.Sprintf("%T", value))
				err := errors.New("VirusTotal upload failed unexpectedly")
				branch.kill(err)
				_ = pipeReader.CloseWithError(err)
				m.finishScan(scanID, "failed", "upload_failed", "VirusTotal scan failed unexpectedly.", nil)
			}
		}()

		req, err := http.NewRequestWithContext(uploadCtx, http.MethodPost, uploadURL, pipeReader)
		if err != nil {
			branch.kill(err)
			_ = pipeReader.CloseWithError(err)
			m.finishScan(scanID, "failed", "upload_error", "Could not build VirusTotal upload request.", nil)
			return
		}
		req.Header.Set("x-apikey", apiKey)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", contentType)
		req.ContentLength = totalContentLength

		m.recordAPIRequest(uploadCtx)
		resp, err := m.client.Do(req)
		if err != nil {
			branch.kill(err)
			_ = pipeReader.CloseWithError(err)
			if errors.Is(err, context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan stopped because the download was canceled.", nil)
				return
			}
			if stored := branch.loadAbortErr(); errors.Is(stored, context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan stopped because the download was canceled.", nil)
				return
			}
			m.finishScan(scanID, "failed", "upload_failed", "Could not upload file to VirusTotal; your download was not affected.", nil)
			return
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || readErr != nil {
			if resp.StatusCode >= 200 && resp.StatusCode < 300 && readErr != nil {
				branch.kill(readErr)
				_ = pipeReader.CloseWithError(readErr)
				m.finishScan(scanID, "failed", "invalid_response", "Could not read the VirusTotal response.", nil)
				return
			}
			branch.kill(fmt.Errorf("HTTP %d", resp.StatusCode))
			_ = pipeReader.CloseWithError(fmt.Errorf("HTTP %d", resp.StatusCode))
			code, msg := m.classifyHTTPError(uploadCtx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
			status := "failed"
			if code == "rate_limited" || code == "quota_exceeded" {
				status = "unavailable"
			}
			m.finishScan(scanID, status, code, msg, nil)
			return
		}

		var envelope struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.Data.ID == "" {
			m.finishScan(scanID, "failed", "invalid_response", "VirusTotal returned an unexpected upload response.", nil)
			return
		}

		// Never accept a verdict for an incomplete stream, even if the
		// remote server returned a successful response early.
		_ = pipeReader.Close()
		computedSHA := <-shaCh
		if computedSHA == "" {
			m.finishScan(scanID, "failed", "upload_failed", "The antivirus upload was incomplete.", nil)
			return
		}
		m.updateScan(scanID, func(s *model.VirusTotalScan) {
			s.Status = "queued"
			s.BytesUploaded = contentLength
			s.SHA256 = computedSHA
		})

		// If the exact SHA-256 is already cached locally and caller did not ask for a rescan,
		// avoid spending extra polling calls.
		if !forceRescan && settings.CacheHours > 0 && len(computedSHA) == 64 {
			if cached, cacheErr := m.store.LookupVirusTotalCacheBySHA256(uploadCtx, computedSHA, time.Duration(settings.CacheHours)*time.Hour); cacheErr == nil && cached != nil {
				m.finishScan(scanID, "completed", "", "", cached)
				return
			}
		}

		m.pollAnalysis(uploadCtx, scanID, apiKey, envelope.Data.ID, safeName, contentLength, computedSHA, releaseKey, settings)
	}()

	return branch
}

func buildMultipartEnvelope(filename string) (header, footer []byte, contentType string, err error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if _, err = writer.CreateFormFile("file", sanitizeScanFilename(filename)); err != nil {
		return nil, nil, "", err
	}
	headerLen := buf.Len()
	header = bytes.Clone(buf.Bytes()[:headerLen])
	if err = writer.Close(); err != nil {
		return nil, nil, "", err
	}
	footer = bytes.Clone(buf.Bytes()[headerLen:])
	return header, footer, writer.FormDataContentType(), nil
}

func sanitizeScanFilename(name string) string {
	cleaned := path.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	if !utf8.ValidString(cleaned) {
		return "download"
	}
	cleaned = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' {
			return -1
		}
		return r
	}, cleaned)
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return "download"
	}
	if len(cleaned) > 255 {
		cleaned = cleaned[:255]
	}
	return cleaned
}
