package virustotal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (m *Manager) fetchUploadURL(ctx context.Context, apiKey string) (uploadURL, code, msg string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.baseURL()+"/files/upload_url", nil)
	if err != nil {
		return "", "upload_error", "Could not prepare VirusTotal upload URL request."
	}
	req.Header.Set("x-apikey", apiKey)
	req.Header.Set("Accept", "application/json")
	m.recordAPIRequest(ctx)
	resp, err := m.client.Do(req)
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
		now := m.now()
		until := now.Add(65 * time.Second)
		code = "rate_limited"
		message = "VirusTotal rate limit reached. Try again shortly."
		if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
			until = now.Add(time.Duration(min(secs, 86400)) * time.Second)
		}
		if strings.Contains(lower, "month") {
			until = nextUTCMonth(now)
			code = "quota_exceeded"
			message = "Monthly VirusTotal API quota exceeded."
		} else if strings.Contains(lower, "day") || strings.Contains(lower, "daily") || strings.Contains(lower, "quotaexceeded") {
			if !strings.Contains(lower, "minute") && !strings.Contains(lower, "hour") {
				until = nextUTCDay(now)
				code = "quota_exceeded"
				message = "Daily VirusTotal API quota exceeded."
			} else if strings.Contains(lower, "hour") {
				until = now.Add(15 * time.Minute)
				code = "quota_exceeded"
				message = "Hourly VirusTotal API quota exceeded."
			}
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_ = m.store.SetVirusTotalCooldown(saveCtx, &until, message)
		cancel()
		return code, message
	default:
		return "upload_failed", fmt.Sprintf("VirusTotal returned HTTP %d.", status)
	}
}
