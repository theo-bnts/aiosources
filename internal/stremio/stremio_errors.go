package stremio

import (
	"context"
	"embed"
	"errors"
	"strings"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

//go:embed errorvideos/*.mp4
var stremioErrorVideosFS embed.FS

var stremioErrorVideoSlugs = map[string]bool{
	"authentication":       true,
	"subscription":         true,
	"pending":              true,
	"not_cached":           true,
	"account_limit":        true,
	"rate_limit":           true,
	"no_matching_file":     true,
	"file_too_large":       true,
	"release_unavailable":  true,
	"provider_unavailable": true,
}

// ErrorVideo returns the precompiled Mist UI MP4 video for an allowlisted
// Stremio playback error slug.
func ErrorVideo(slug string) ([]byte, bool) {
	if !stremioErrorVideoSlugs[slug] {
		return nil, false
	}
	data, err := stremioErrorVideosFS.ReadFile("errorvideos/" + slug + ".mp4")
	if err != nil {
		return nil, false
	}
	return data, true
}

func stremioErrorVideoSlug(code string) string {
	switch code {
	case "authentication", "subscription", "pending", "not_cached", "account_limit", "rate_limit", "no_matching_file", "file_too_large", "provider_unavailable":
		return code
	case "invalid_torrent", "transfer_failed", "not_found":
		return "release_unavailable"
	default:
		return "provider_unavailable"
	}
}

// PlaybackErrorInfo maps playback errors that benefit from an in-player
// explanation video, leaving access/filter/validation errors untouched.
func PlaybackErrorInfo(err error) (code, slug string, retryAfter int, ok bool) {
	if err == nil {
		return "", "", 0, false
	}
	if errors.Is(err, debrid.ErrPending) {
		return "pending", "pending", 10, true
	}
	var providerErr *debrid.Error
	if errors.As(err, &providerErr) {
		return providerErr.Code, stremioErrorVideoSlug(providerErr.Code), providerErr.RetryAfter, true
	}
	if errors.Is(err, debrid.ErrNoMatchingFile) {
		return "no_matching_file", "no_matching_file", 0, true
	}
	if errors.Is(err, outbound.ErrInvalidResponse) {
		return "invalid_response", "provider_unavailable", 0, true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", "provider_unavailable", 0, true
	}
	return "", "", 0, false
}

// IsAccountServiceError reports whether a service error code reflects an
// account-level blocker (invalid key or inactive subscription) that prevents
// playback even when previously cached streams exist.
func IsAccountServiceError(code string) bool {
	return code == "authentication" || code == "subscription"
}

func ServiceErrorCode(err error) string {
	if err == nil ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, debrid.ErrPending) ||
		errors.Is(err, debrid.ErrNoMatchingFile) ||
		errors.Is(err, model.ErrInvalid) ||
		errors.Is(err, model.ErrNotFound) ||
		errors.Is(err, model.ErrConflict) ||
		errors.Is(err, model.ErrBusy) {
		return ""
	}
	var cleanupErr *debrid.CleanupError
	if errors.As(err, &cleanupErr) {
		if code := ServiceErrorCode(cleanupErr.Cause); IsAccountServiceError(code) {
			return code
		}
		return ""
	}
	var providerErr *debrid.Error
	if errors.As(err, &providerErr) {
		switch providerErr.Code {
		case "authentication", "subscription", "account_limit", "rate_limit", "provider_unavailable", "timeout", "invalid_response":
			return providerErr.Code
		default:
			return ""
		}
	}
	if errors.Is(err, outbound.ErrAuth) {
		return "authentication"
	}
	if errors.Is(err, outbound.ErrInvalidResponse) {
		return "invalid_response"
	}
	return ""
}

func ErrorStream(base, service, code, audience string) Stream {
	serviceName := model.ServiceName(service)
	summary, action := stremioErrorStreamCopy(serviceName, code, audience)
	streamURL := strings.TrimRight(base, "/") + "/stremio/errors/" + stremioErrorVideoSlug(code) + ".mp4"
	return Stream{
		Name:  "⚠️ AIOSources\n" + serviceName,
		Title: strings.Join([]string{summary, action, "🔍 AIOSources 🌐 " + serviceName}, "\n"),
		URL:   streamURL,
		Hints: Behavior{
			NotWebReady: !strings.HasPrefix(base, "https://"),
		},
	}
}

func stremioErrorStreamCopy(serviceName, code, audience string) (summary, action string) {
	switch code {
	case "authentication":
		summary = "🔑 " + serviceName + " refused your API key"
		switch audience {
		case "admin":
			action = "Update the " + serviceName + " secret in Administration → Security → Secrets."
		case "instance":
			action = "The instance's " + serviceName + " key was refused. Contact the instance administrator or try again later."
		default:
			action = "Update your " + serviceName + " key in AIOSources and reinstall your Stremio link."
		}
	case "subscription":
		summary = "💳 " + serviceName + " requires an active subscription"
		switch audience {
		case "admin":
			action = "Renew your " + serviceName + " subscription or update the secret in Administration → Security → Secrets."
		case "instance":
			action = "The instance's " + serviceName + " subscription is inactive. Contact the instance administrator or try again later."
		default:
			action = "Renew your " + serviceName + " subscription or update your key in AIOSources."
		}
	case "account_limit":
		summary = "⛔ " + serviceName + " account limit reached"
		action = "Free active torrents or storage on your " + serviceName + " account, then try again."
	case "rate_limit":
		summary = "⏳ " + serviceName + " rate limit reached"
		action = "Wait a moment before loading more streams."
	case "timeout":
		summary = "⏱️ " + serviceName + " timed out"
		action = "The provider did not respond in time. Try again shortly."
	case "invalid_response":
		summary = "⚠️ " + serviceName + " returned an unusable response"
		action = "Try again shortly or check the provider status."
	default:
		summary = "🌐 " + serviceName + " is temporarily unavailable"
		action = "Try again later or use another debrid service."
	}
	return summary, action
}
