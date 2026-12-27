package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

// Error retains a fixed category, never an upstream message, URL or key.
// RetryAfter is bounded and only meaningful for temporary provider failures.
type Error struct {
	Code string
	// Service is the provider's display name when one request checks several.
	Service    string
	HTTPCode   int
	RetryAfter int
	cause      error
}

// CleanupError wraps a failure deleting a temporary probe transfer after
// availability was already determined. Callers still stop further probes
// to avoid accumulating transfers, without treating the probe as failed.
type CleanupError struct{ Cause error }

func (e *CleanupError) Error() string { return e.Cause.Error() }

func (e *CleanupError) Unwrap() error { return e.Cause }

// itemError marks a failure without a usable reason in a call naming a single
// transfer or file. It says nothing about the service, whose account-wide calls
// report real outages.
type itemError struct{ cause error }

func (e *itemError) Error() string { return e.cause.Error() }

func (e *itemError) Unwrap() error { return e.cause }

// ItemFailure limits an answer without a usable reason to the transfer or file
// it was about.
func ItemFailure(err error) error {
	var remote *Error
	if errors.Is(err, outbound.ErrInvalidResponse) || errors.As(err, &remote) && remote.Code == "provider_error" {
		return &itemError{err}
	}
	return err
}

func (e *Error) Error() string {
	message := model.ProviderFailureMessage(e.Code)
	if e.Service != "" {
		return e.Service + ": " + message
	}
	return message
}

func (e *Error) Unwrap() error { return e.cause }

func (e *Error) HTTPStatus() int {
	switch e.Code {
	case "rate_limit":
		return http.StatusTooManyRequests
	case "account_limit", "not_cached":
		return http.StatusConflict
	case "subscription", "address_blocked":
		return http.StatusForbidden
	case "provider_unavailable", "timeout":
		return http.StatusServiceUnavailable
	case "invalid_torrent", "file_too_large", "packed_archive", "transfer_failed":
		return http.StatusUnprocessableEntity
	case "not_found":
		return http.StatusNotFound
	default:
		// A provider credential failure must not expire the admin session.
		return http.StatusBadGateway
	}
}

// Codes come from the providers' error tables; unrecognized values are not kept.
// https://docs.alldebrid.com/ and https://api-docs.torbox.app/
func providerResponseError(raw json.RawMessage) *Error {
	var code string
	if json.Unmarshal(raw, &code) != nil {
		var object struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &object)
		code = object.Code
	}
	category := "provider_error"
	switch code {
	case "AUTH_MISSING_APIKEY", "AUTH_BAD_APIKEY", "AUTH_USER_BANNED", "AUTH_MISSING_HEADER", "AUTH_USER_INACTIVE", "AUTH_BAD_AGENT", "NO_AUTH", "BAD_TOKEN", "INVALID_TOKEN", "EXPIRED_TOKEN", "AUTH_ERROR", "OAUTH_VERIFICATION_ERROR":
		category = "authentication"
	case "AUTH_BLOCKED", "NO_SERVER", "MAGNET_NO_SERVER":
		category = "address_blocked"
	case "MAGNET_TOO_MANY", "MAGNET_TOO_MANY_ACTIVE", "LINK_TOO_MANY_DOWNLOADS", "LINK_HOST_LIMIT_REACHED", "FREE_TRIAL_LIMIT_REACHED", "MONTHLY_LIMIT", "ACTIVE_LIMIT", "DAILY_LIMIT", "DAILY_BANDWIDTH_LIMIT_EXCEEDED", "CONCURRENT_LIMIT", "DIFF_ISSUE":
		category = "account_limit"
	case "MUST_BE_PREMIUM", "MAGNET_MUST_BE_PREMIUM", "FREE_TRIAL_EXPIRED", "PLAN_RESTRICTED_FEATURE":
		category = "subscription"
	case "COOLDOWN_LIMIT", "RATE_LIMIT":
		category = "rate_limit"
	case "MAINTENANCE", "LINK_HOST_UNAVAILABLE", "LINK_HOST_FULL", "DATABASE_ERROR", "NO_SERVERS_AVAILABLE_ERROR", "SEARCH_ERROR":
		category = "provider_unavailable"
	case "MAGNET_INVALID_URI", "MAGNET_INVALID_FILE", "MAGNET_NO_URI", "USER_LINK_INVALID", "LINK_PASS_PROTECTED", "LINK_HOST_NOT_SUPPORTED", "BOZO_TORRENT", "ITEM_NOT_ALLOWED":
		category = "invalid_torrent"
	case "MAGNET_TOO_LARGE", "MAGNET_MAGNET_TOO_BIG", "DOWNLOAD_TOO_LARGE":
		category = "file_too_large"
	case "MAGNET_INVALID_ID", "LINK_DOWN", "ITEM_NOT_FOUND", "LINK_OFFLINE":
		category = "not_found"
	case "DOWNLOAD_NOT_CACHED":
		category = "not_cached"
	// These are the failed states of one AllDebrid magnet, and TorBox failing to
	// add one torrent. The cooldown is not documented: it follows a failed
	// transfer for a while, for example when the torrent has no peer.
	case "MAGNET_PROCESSING_COOLDOWN", "MAGNET_UPLOAD_FAILED", "MAGNET_INTERNAL_ERROR", "MAGNET_CANT_BOOTSTRAP", "MAGNET_TOOK_TOO_LONG", "MAGNET_LINKS_REMOVED", "MAGNET_PROCESSING_FAILED", "DOWNLOAD_SERVER_ERROR":
		category = "transfer_failed"
	}
	return NewError(category, "")
}

func NewError(code, retryAfter string) *Error {
	e := &Error{Code: code}
	if code == "authentication" {
		e.cause = outbound.ErrAuth
	}
	if code == "timeout" {
		e.cause = context.DeadlineExceeded
	}
	if code == "rate_limit" || code == "provider_unavailable" || code == "timeout" {
		e.RetryAfter = 60
		if delay, ok := outbound.RetryAfter(retryAfter, time.Now()); ok {
			e.RetryAfter = int(math.Ceil(min(max(delay, time.Second), time.Hour).Seconds()))
		}
	}
	return e
}

func providerHTTPError(status int, retryAfter string, decoded *Error) *Error {
	var err *Error
	switch {
	case status == http.StatusTooManyRequests:
		// AllDebrid also reports full accounts with HTTP 429. Waiting alone
		// does not free capacity; preserve that documented account failure.
		if decoded != nil && decoded.Code == "account_limit" {
			err = decoded
		} else {
			err = NewError("rate_limit", retryAfter)
		}
	case status >= 500 && (decoded == nil || decoded.Code == "provider_error" || decoded.Code == "not_found"):
		// Services also report precise causes, such as a full account, with a
		// 5xx status. An outage must not make a saved preparation look deleted.
		err = NewError("provider_unavailable", retryAfter)
	case decoded != nil && decoded.Code != "provider_error":
		err = NewError(decoded.Code, retryAfter)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		err = NewError("authentication", "")
	default:
		err = NewError("provider_error", "")
	}
	err.HTTPCode = status
	return err
}

func FailureCode(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, outbound.ErrAuth):
		return "authentication"
	case errors.Is(err, outbound.ErrInvalidResponse):
		return "invalid_response"
	}
	var remote *Error
	if errors.As(err, &remote) {
		return remote.Code
	}
	return "provider_error"
}

// IsItemError reports whether err describes an individual transfer or cache
// entry rather than an account, quota, or provider-wide failure.
func IsItemError(err error) bool {
	var cleanupErr *CleanupError
	if errors.As(err, &cleanupErr) {
		return false
	}
	var itemErr *itemError
	if errors.As(err, &itemErr) {
		return true
	}
	switch FailureCode(err) {
	case "not_found", "not_cached", "invalid_torrent", "file_too_large", "packed_archive", "transfer_failed":
		return true
	}
	return false
}

func StopChecks(err error) bool {
	switch FailureCode(err) {
	case "authentication", "address_blocked", "subscription", "rate_limit", "account_limit", "provider_unavailable", "timeout", "cancelled":
		return true
	}
	return false
}
