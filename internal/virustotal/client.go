package virustotal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
)

// send counts one API request. Any answer other than a refusal ends a series of them.
func (m *Manager) send(req *http.Request) (*http.Response, error) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), 5*time.Second)
	_ = m.store.IncrementVirusTotalQuota(saveCtx, m.now(), 1)
	cancel()
	resp, err := m.client.Do(req)
	if err == nil && resp.StatusCode != http.StatusTooManyRequests {
		m.mu.Lock()
		m.refusedUntil = time.Time{}
		m.mu.Unlock()
	}
	return resp, err
}

func (m *Manager) fetchUploadURL(ctx context.Context, apiKey string) (uploadURL, code, msg string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.baseURL()+"/files/upload_url", nil)
	if err != nil {
		return "", "upload_error", "Could not prepare VirusTotal upload URL request."
	}
	req.Header.Set("x-apikey", apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := m.send(req)
	if err != nil {
		return "", "upload_failed", "Could not contact VirusTotal for a large-file upload URL."
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || readErr != nil {
		if resp.StatusCode == http.StatusOK && readErr != nil {
			return "", "invalid_response", "Could not read the VirusTotal response."
		}
		c, message := m.classifyHTTPError(ctx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
		return "", c, message
	}
	var envelope struct {
		Data string `json:"data"`
	}
	if json.Unmarshal(body, &envelope) != nil || !m.validUploadURL(envelope.Data) {
		return "", "invalid_response", "VirusTotal returned an invalid upload URL."
	}
	return envelope.Data, "", ""
}

func (m *Manager) validUploadURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 8192 || u.Hostname() == "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if m.allowHTTPBase && u.Scheme == "http" {
		base, bErr := url.Parse(m.baseURL())
		return bErr == nil && strings.EqualFold(base.Host, u.Host)
	}
	return false
}

func (m *Manager) classifyHTTPError(ctx context.Context, status int, retryAfter string, body []byte) (code, message string) {
	var vtErr struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &vtErr)
	lower := strings.ToLower(vtErr.Error.Code + " " + vtErr.Error.Message)

	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		if strings.Contains(lower, "credential") || strings.Contains(lower, "auth") || status == http.StatusUnauthorized {
			m.mu.Lock()
			m.authError = true
			m.mu.Unlock()
			return "api_auth_error", "VirusTotal rejected the configured API key."
		}
		return "forbidden", "VirusTotal denied this request for the configured API key."
	case http.StatusRequestEntityTooLarge:
		return "file_too_large", "File exceeds VirusTotal's maximum upload size (650 MB)."
	case http.StatusTooManyRequests:
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		now := m.now()
		until := now.Add(65 * time.Second)
		code = "rate_limited"
		message = "VirusTotal rate limit reached. Try again shortly."
		if delay, ok := outbound.RetryAfter(retryAfter, now); ok && delay > 0 {
			until = now.Add(min(delay, 24*time.Hour))
		}
		switch m.exhaustedPeriod(saveCtx, now, lower) {
		case "month":
			until = nextUTCMonth(now)
			code = "quota_exceeded"
			message = "Monthly VirusTotal API quota exceeded."
		case "day":
			until = nextUTCDay(now)
			code = "quota_exceeded"
			message = "Daily VirusTotal API quota exceeded."
		case "hour":
			until = now.Add(15 * time.Minute)
			code = "quota_exceeded"
			message = "Hourly VirusTotal API quota exceeded."
		}
		_ = m.store.SetVirusTotalCooldown(saveCtx, &until, message)
		return code, message
	default:
		return "upload_failed", fmt.Sprintf("VirusTotal returned HTTP %d.", status)
	}
}

// exhaustedPeriod finds which limit a refusal is about. VirusTotal uses one
// error code for its minute, daily and monthly quotas, so a message that does
// not name a single period is a short pause unless the local counters are full
// or requests are still refused after that pause.
func (m *Manager) exhaustedPeriod(ctx context.Context, now time.Time, message string) string {
	named := []string{}
	for _, period := range [][]string{{"month"}, {"day", "daily"}, {"hour"}, {"minute"}} {
		if slices.ContainsFunc(period, func(word string) bool { return strings.Contains(message, word) }) {
			named = append(named, period[0])
		}
	}
	if len(named) == 1 {
		return named[0]
	}
	settings, err := m.store.VirusTotalSettingsCached(ctx)
	if err != nil {
		return ""
	}
	daily, monthly, _, _, _, err := m.store.VirusTotalQuotaUsage(ctx, now)
	if err != nil {
		return ""
	}
	if settings.MonthlyLimit > 0 && monthly >= settings.MonthlyLimit {
		return "month"
	}
	if settings.DailyLimit > 0 && daily >= settings.DailyLimit {
		return "day"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refusedUntil.IsZero() {
		m.refusedUntil = now.Add(time.Minute)
	} else if now.After(m.refusedUntil) {
		return "day"
	}
	return ""
}
