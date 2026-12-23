package virustotal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (m *Manager) pollAnalysis(ctx context.Context, scanID, apiKey, analysisID, filename string, fileSize int64, computedSHA, releaseKey string, initialSettings model.VirusTotalSettings) {
	maxDur := m.MaxPollDuration
	if maxDur <= 0 {
		maxDur = DefaultPollMaxDuration
	}
	pollCtx, cancel := context.WithTimeout(ctx, maxDur)
	defer cancel()

	started := m.now()
	delay := m.InitialPollDelay
	if delay <= 0 {
		delay = 15 * time.Second
	}
	endpoint := m.baseURL() + "/analyses/" + url.PathEscape(analysisID)
	// VirusTotal has the file, so its report page stays useful without a verdict.
	unresolved := func(status, code, message string) {
		m.finishScan(scanID, status, code, message, buildPendingFallbackReport(computedSHA, filename, fileSize, m.now()))
	}

	for {
		timer := time.NewTimer(delay)
		select {
		case <-pollCtx.Done():
			timer.Stop()
			if errors.Is(ctx.Err(), context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan interrupted while shutting down.", nil)
			} else {
				unresolved("failed", "analysis_timeout", "VirusTotal analysis is still queued after waiting. Check the report link directly.")
			}
			return
		case <-timer.C:
		}

		settings, err := m.store.VirusTotalSettingsCached(pollCtx)
		if err != nil {
			settings = initialSettings
		}
		daily, monthly, cooldownUntil, cooldownReason, _, qErr := m.store.VirusTotalQuotaUsage(pollCtx, m.now())
		if qErr == nil {
			if cooldownUntil != nil && cooldownUntil.After(m.now()) {
				wait := cooldownUntil.Sub(m.now())
				if wait > 2*time.Minute {
					msg := cooldownReason
					if msg == "" {
						msg = "VirusTotal API quota exceeded while waiting for analysis results."
					}
					unresolved("unavailable", "quota_exceeded", msg)
					return
				}
				delay = wait
				continue
			}
			if (settings.DailyLimit > 0 && daily >= settings.DailyLimit) || (settings.MonthlyLimit > 0 && monthly >= settings.MonthlyLimit) {
				unresolved("unavailable", "quota_exceeded", "VirusTotal API quota reached before results finished.")
				return
			}
		}

		if err := m.waitMinuteSlot(pollCtx, settings.RequestsPerMinute); err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan interrupted while shutting down.", nil)
			} else {
				unresolved("failed", "analysis_timeout", "Timed out waiting for a VirusTotal rate-limit slot.")
			}
			return
		}

		reqCtx, reqCancel := context.WithTimeout(pollCtx, 20*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			reqCancel()
			unresolved("failed", "poll_error", "Could not query VirusTotal analysis status.")
			return
		}
		req.Header.Set("x-apikey", apiKey)
		req.Header.Set("Accept", "application/json")
		resp, err := m.send(req)
		if err != nil {
			reqCancel()
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		reqCancel()

		if resp.StatusCode == http.StatusTooManyRequests {
			code, msg := m.classifyHTTPError(pollCtx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
			if code == "quota_exceeded" {
				unresolved("unavailable", code, msg)
				return
			}
			delay = max(30*time.Second, m.nextPollDelay(started, settings.RequestsPerMinute))
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			code, msg := m.classifyHTTPError(pollCtx, resp.StatusCode, "", body)
			unresolved("failed", code, msg)
			return
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || readErr != nil {
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}

		var payload struct {
			Data struct {
				Attributes struct {
					Status string `json:"status"`
					Date   int64  `json:"date"`
					Stats  struct {
						Malicious        int `json:"malicious"`
						Suspicious       int `json:"suspicious"`
						Undetected       int `json:"undetected"`
						Harmless         int `json:"harmless"`
						Timeout          int `json:"timeout"`
						ConfirmedTimeout int `json:"confirmed-timeout"`
						Failure          int `json:"failure"`
						TypeUnsupported  int `json:"type-unsupported"`
					} `json:"stats"`
				} `json:"attributes"`
			} `json:"data"`
			Meta struct {
				FileInfo struct {
					SHA256 string `json:"sha256"`
					Size   int64  `json:"size"`
				} `json:"file_info"`
			} `json:"meta"`
		}
		if json.Unmarshal(body, &payload) != nil {
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}
		status := payload.Data.Attributes.Status
		if status != "completed" {
			nextState := "queued"
			if status == "in-progress" {
				nextState = "analyzing"
			}
			m.updateScan(scanID, func(s *model.VirusTotalScan) {
				s.Status = nextState
			})
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}

		hashHex := strings.ToLower(strings.TrimSpace(payload.Meta.FileInfo.SHA256))
		if len(hashHex) != 64 {
			hashHex = computedSHA
		}
		finalSize := fileSize
		if finalSize <= 0 && payload.Meta.FileInfo.Size > 0 {
			finalSize = payload.Meta.FileInfo.Size
		}
		rawStats := payload.Data.Attributes.Stats
		stats := model.VirusTotalStats{
			Malicious:        rawStats.Malicious,
			Suspicious:       rawStats.Suspicious,
			Undetected:       rawStats.Undetected,
			Harmless:         rawStats.Harmless,
			Timeout:          rawStats.Timeout,
			ConfirmedTimeout: rawStats.ConfirmedTimeout,
			Failure:          rawStats.Failure,
			TypeUnsupported:  rawStats.TypeUnsupported,
		}
		scannedAt := m.now()
		if payload.Data.Attributes.Date > 0 {
			scannedAt = time.Unix(payload.Data.Attributes.Date, 0).UTC()
		}
		report := model.VirusTotalReport{
			SHA256:    hashHex,
			Filename:  filename,
			FileSize:  finalSize,
			Verdict:   stats.Verdict(),
			Stats:     stats,
			ScannedAt: scannedAt,
		}
		if len(hashHex) == 64 {
			report.ReportURL = "https://www.virustotal.com/gui/file/" + hashHex
			if settings.CacheHours > 0 {
				saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(pollCtx), 5*time.Second)
				_ = m.store.SaveVirusTotalCache(saveCtx, report, releaseKey)
				saveCancel()
			}
		}
		m.finishScan(scanID, "completed", "", "", &report)
		return
	}
}

func buildPendingFallbackReport(sha256Hex, filename string, fileSize int64, now time.Time) *model.VirusTotalReport {
	if len(sha256Hex) != 64 {
		return nil
	}
	return &model.VirusTotalReport{
		SHA256:    sha256Hex,
		Filename:  filename,
		FileSize:  fileSize,
		Verdict:   "inconclusive",
		ReportURL: "https://www.virustotal.com/gui/file/" + sha256Hex,
		ScannedAt: now,
	}
}

func (m *Manager) nextPollDelay(started time.Time, rpm int) time.Duration {
	base := m.MinPollInterval
	if base <= 0 {
		base = 20 * time.Second
	}
	if rpm > 0 && base >= time.Second {
		paced := time.Duration((60+rpm-1)/rpm+5) * time.Second
		if paced > base {
			base = paced
		}
	}
	elapsed := m.now().Sub(started)
	if base >= time.Second {
		if elapsed > 5*time.Minute && base < 45*time.Second {
			return 45 * time.Second
		}
		if elapsed > 2*time.Minute && base < 30*time.Second {
			return 30 * time.Second
		}
	}
	return base
}
