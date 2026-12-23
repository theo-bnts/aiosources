package virustotal

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func nextUTCDay(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

func nextUTCMonth(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

// minuteWaitLocked returns how long until n more requests fit in the last minute.
func (m *Manager) minuteWaitLocked(now time.Time, rpm, n int) time.Duration {
	cutoff := now.Add(-time.Minute)
	m.minuteStamps = slices.DeleteFunc(m.minuteStamps, func(ts time.Time) bool { return !ts.After(cutoff) })
	excess := len(m.minuteStamps) + n - rpm
	if excess <= 0 {
		return 0
	}
	if excess > len(m.minuteStamps) {
		return time.Minute
	}
	return m.minuteStamps[excess-1].Add(time.Minute).Sub(now)
}

func (m *Manager) minuteWindowState(now time.Time, rpm, n int) (used, waitSeconds int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wait := m.minuteWaitLocked(now, rpm, n)
	return len(m.minuteStamps), wholeSeconds(wait)
}

// reserveMinuteSlots takes all n slots or none.
func (m *Manager) reserveMinuteSlots(now time.Time, rpm, n int) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if wait := m.minuteWaitLocked(now, rpm, n); wait > 0 {
		return wait
	}
	for range n {
		m.minuteStamps = append(m.minuteStamps, now)
	}
	return 0
}

func (m *Manager) waitMinuteSlot(ctx context.Context, rpm int) error {
	for {
		wait := m.reserveMinuteSlots(m.now(), rpm, 1)
		if wait == 0 {
			return nil
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func wholeSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

func (m *Manager) QuotaStatus(ctx context.Context) (model.VirusTotalQuotaStatus, error) {
	settings, err := m.store.VirusTotalSettingsCached(ctx)
	if err != nil {
		return model.VirusTotalQuotaStatus{}, err
	}
	now := m.now()
	daily, monthly, cooldownUntil, cooldownReason, cachedCount, err := m.store.VirusTotalQuotaUsage(ctx, now)
	if err != nil {
		return model.VirusTotalQuotaStatus{}, err
	}
	minUsed, minReset := m.minuteWindowState(now, settings.RequestsPerMinute, 1)
	m.mu.Lock()
	authErr := m.authError
	m.mu.Unlock()
	return model.VirusTotalQuotaStatus{
		MinuteUsed:         minUsed,
		MinuteLimit:        settings.RequestsPerMinute,
		MinuteResetSeconds: minReset,
		DailyUsed:          daily,
		DailyLimit:         settings.DailyLimit,
		DailyResetAt:       nextUTCDay(now),
		MonthlyUsed:        monthly,
		MonthlyLimit:       settings.MonthlyLimit,
		MonthlyResetAt:     nextUTCMonth(now),
		CooldownUntil:      cooldownUntil,
		CooldownReason:     cooldownReason,
		AuthError:          authErr,
		ActiveScans:        len(m.slots),
		MaxConcurrentScans: cap(m.slots),
		CachedVerdicts:     cachedCount,
	}, nil
}

// uploadRequests counts the requests sent as soon as the download starts. At
// least one more reads the result.
func uploadRequests(size, directLimit int64) int {
	if size > directLimit {
		return 2 // upload_url + upload
	}
	return 1
}

// Evaluate computes whether VirusTotal scanning should be offered for a download.
// When Enabled is false or Allowed is false for the caller, the UI skips the prompt completely.
func (m *Manager) Evaluate(ctx context.Context, actor model.NetworkActor, mediaType string, size int64, releaseKey string, directDownload bool) (model.VirusTotalEligibility, error) {
	if m == nil || m.store == nil {
		return model.VirusTotalEligibility{}, nil
	}
	settings, err := m.store.VirusTotalSettingsCached(ctx)
	if err != nil {
		return model.VirusTotalEligibility{}, err
	}
	if !settings.Enabled {
		return model.VirusTotalEligibility{Enabled: false, Allowed: false, Code: "disabled"}, nil
	}
	if !settings.AllowsActor(actor) {
		return model.VirusTotalEligibility{Enabled: true, Allowed: false, Code: "not_allowed"}, nil
	}
	if !settings.AllowsCategory(mediaType) {
		return model.VirusTotalEligibility{Enabled: true, Allowed: false, Code: "category_excluded"}, nil
	}
	maxBytes := settings.MaxFileBytes()
	out := model.VirusTotalEligibility{
		Enabled:  true,
		Allowed:  true,
		MaxBytes: maxBytes,
	}
	if settings.CacheHours > 0 && releaseKey != "" {
		if cached, cacheErr := m.store.LookupVirusTotalCacheByRelease(ctx, releaseKey, time.Duration(settings.CacheHours)*time.Hour); cacheErr == nil && cached != nil {
			out.CachedReport = cached
		}
	}
	if settings.APIKeySecret == "" {
		out.Code = "no_api_key"
		out.Reason = "VirusTotal API key is not configured."
		return out, nil
	}
	admin := actor.Role == model.NetworkAudienceAdmin || actor.Role == ""
	if directDownload {
		out.Code = "direct_download"
		out.Reason = "Unavailable for direct browser downloads."
		if admin {
			out.Reason = "Unavailable for direct browser downloads. Route this service’s downloads through the server to enable antivirus scanning."
		}
		return out, nil
	}
	if size > 0 && size > maxBytes {
		out.Code = "file_too_large"
		out.Reason = fmt.Sprintf("File exceeds the %d MB VirusTotal limit.", settings.MaxFileMiB)
		return out, nil
	}
	m.mu.Lock()
	authErr := m.authError
	m.mu.Unlock()
	if authErr {
		out.Code = "api_auth_error"
		out.Reason = "Antivirus scanning is temporarily unavailable."
		if admin {
			out.Reason = "The configured VirusTotal API key was rejected. Check Security settings."
		}
		return out, nil
	}
	now := m.now()
	daily, monthly, cooldownUntil, cooldownReason, _, err := m.store.VirusTotalQuotaUsage(ctx, now)
	if err != nil {
		return model.VirusTotalEligibility{}, err
	}
	if cooldownUntil != nil && cooldownUntil.After(now) {
		secs := wholeSeconds(cooldownUntil.Sub(now))
		out.RetryAfterSeconds = secs
		if secs <= 120 {
			out.Code = "rate_limited"
			out.Reason = fmt.Sprintf("VirusTotal rate limit active. Try again in %ds.", secs)
		} else {
			out.Code = "quota_exceeded"
			if cooldownReason != "" {
				out.Reason = cooldownReason
			} else {
				out.Reason = "VirusTotal API quota exceeded. Scanning will resume automatically after reset."
			}
		}
		return out, nil
	}
	immediate := uploadRequests(size, m.directUploadLimit())
	needed := immediate + 1
	if settings.DailyLimit > 0 && daily+needed > settings.DailyLimit {
		out.Code = "quota_exceeded"
		out.Reason = fmt.Sprintf("Daily VirusTotal quota reached (%d / %d requests).", daily, settings.DailyLimit)
		return out, nil
	}
	if settings.MonthlyLimit > 0 && monthly+needed > settings.MonthlyLimit {
		out.Code = "quota_exceeded"
		out.Reason = fmt.Sprintf("Monthly VirusTotal quota reached (%d / %d requests).", monthly, settings.MonthlyLimit)
		return out, nil
	}
	if immediate > settings.RequestsPerMinute {
		out.Code = "quota_exceeded"
		out.Reason = fmt.Sprintf("Scanning files above %d MB needs at least %d VirusTotal requests per minute.", m.directUploadLimit()>>20, immediate)
		return out, nil
	}
	if minUsed, wait := m.minuteWindowState(now, settings.RequestsPerMinute, immediate); wait > 0 {
		out.Code = "rate_limited"
		out.RetryAfterSeconds = wait
		out.Reason = fmt.Sprintf("Per-minute VirusTotal limit reached (%d / %d). Available in %ds.", minUsed, settings.RequestsPerMinute, wait)
		return out, nil
	}
	if len(m.slots) >= cap(m.slots) {
		out.Code = "busy"
		out.Reason = fmt.Sprintf("Maximum concurrent scans in progress (%d / %d). Try again shortly.", len(m.slots), cap(m.slots))
		return out, nil
	}
	out.Available = true
	return out, nil
}
