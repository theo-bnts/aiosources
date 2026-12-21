package virustotal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

// RateLimitError carries a sanitized rate-limit message and bounded Retry-After delay.
type RateLimitError struct {
	Message    string
	RetryAfter int
}

func (e *RateLimitError) Error() string { return e.Message }

type TestResult struct {
	Valid             bool   `json:"valid"`
	Message           string `json:"message"`
	DurationMS        int64  `json:"duration_ms"`
	RemoteDailyUsed   *int   `json:"remote_daily_used,omitempty"`
	RemoteDailyLimit  *int   `json:"remote_daily_limit,omitempty"`
	RemoteMonthlyUsed *int   `json:"remote_monthly_used,omitempty"`
	RemoteMonthlyMax  *int   `json:"remote_monthly_limit,omitempty"`
	QuotaAPI          bool   `json:"quota_api"`
}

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

// TestAPIKey validates a stored VirusTotal secret using a lightweight EICAR hash
// lookup (works on both free and paid tiers) and opportunistically inspects
// overall_quotas when supported by the account tier.
func (m *Manager) TestAPIKey(ctx context.Context, secretRef string) (TestResult, error) {
	if strings.TrimSpace(secretRef) == "" {
		return TestResult{}, model.NewValidationError("Select a VirusTotal API key from Secrets first")
	}
	apiKey, err := m.secrets(ctx, secretRef)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return TestResult{}, model.NewValidationError("The selected VirusTotal secret could not be resolved")
	}
	apiKey = strings.TrimSpace(apiKey)

	started := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(testCtx, http.MethodGet, m.baseURL()+"/files/"+eicarSHA256, nil)
	if err != nil {
		return TestResult{}, errors.New("Could not prepare VirusTotal verification request")
	}
	req.Header.Set("x-apikey", apiKey)
	req.Header.Set("Accept", "application/json")

	m.recordAPIRequest(testCtx)
	resp, err := m.client.Do(req)
	if err != nil {
		return TestResult{}, errors.New("Could not reach VirusTotal. Check your network and proxy routing.")
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	resp.Body.Close()

	durationMS := time.Since(started).Milliseconds()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return TestResult{Valid: false, Message: "VirusTotal rejected this API key.", DurationMS: durationMS}, errors.New("VirusTotal rejected this API key")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := 65
		if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
			retryAfter = min(secs, 3600)
		}
		_, msg := m.classifyHTTPError(testCtx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
		return TestResult{Valid: false, Message: msg, DurationMS: durationMS}, &RateLimitError{Message: msg, RetryAfter: retryAfter}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return TestResult{Valid: false, Message: fmt.Sprintf("VirusTotal returned HTTP %d.", resp.StatusCode), DurationMS: durationMS}, fmt.Errorf("VirusTotal returned HTTP %d", resp.StatusCode)
	}

	m.ClearAuthError()
	result := TestResult{
		Valid:      true,
		Message:    "VirusTotal API key verified.",
		DurationMS: durationMS,
	}

	// Best-effort quota inspection: paid keys return 200; free public keys return 403.
	qReq, qErr := http.NewRequestWithContext(testCtx, http.MethodGet, m.baseURL()+"/users/"+url.PathEscape(apiKey)+"/overall_quotas", nil)
	if qErr == nil {
		qReq.Header.Set("x-apikey", apiKey)
		qReq.Header.Set("Accept", "application/json")
		if qResp, doErr := m.client.Do(qReq); doErr == nil {
			qBody, _ := io.ReadAll(io.LimitReader(qResp.Body, 256<<10))
			qResp.Body.Close()
			if qResp.StatusCode == http.StatusOK {
				var qPayload struct {
					Data struct {
						Daily struct {
							User struct {
								Allowed int `json:"allowed"`
								Used    int `json:"used"`
							} `json:"user"`
						} `json:"api_requests_daily"`
						Monthly struct {
							User struct {
								Allowed int `json:"allowed"`
								Used    int `json:"used"`
							} `json:"user"`
						} `json:"api_requests_monthly"`
					} `json:"data"`
				}
				if json.Unmarshal(qBody, &qPayload) == nil && (qPayload.Data.Daily.User.Allowed > 0 || qPayload.Data.Monthly.User.Allowed > 0) {
					du, dl := qPayload.Data.Daily.User.Used, qPayload.Data.Daily.User.Allowed
					mu, ml := qPayload.Data.Monthly.User.Used, qPayload.Data.Monthly.User.Allowed
					result.QuotaAPI = true
					result.RemoteDailyUsed = &du
					result.RemoteDailyLimit = &dl
					result.RemoteMonthlyUsed = &mu
					result.RemoteMonthlyMax = &ml
					result.Message = fmt.Sprintf("VirusTotal API key verified (daily: %d/%d, monthly: %d/%d).", du, dl, mu, ml)
				}
			}
		}
	}
	return result, nil
}
