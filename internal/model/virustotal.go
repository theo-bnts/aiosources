package model

import (
	"slices"
	"strings"
	"time"
)

const (
	VirusTotalMaxFileMiB        = 650
	VirusTotalMaxFileBytes      = int64(VirusTotalMaxFileMiB) << 20 // 681,574,400 bytes
	VirusTotalDirectUploadBytes = int64(32) << 20                   // 33,554,432 bytes
)

var validVirusTotalCategories = []string{"movie", "tv", "game", "software", "music", "book", "other"}

func DefaultVirusTotalSettings() VirusTotalSettings {
	return VirusTotalSettings{
		Revision:          1,
		Enabled:           false,
		APIKeySecret:      "",
		MaxFileMiB:        VirusTotalMaxFileMiB,
		RequestsPerMinute: 4,
		DailyLimit:        500,
		MonthlyLimit:      15500,
		CacheHours:        168,
		AllowAdmin:        true,
		AllowTrusted:      false,
		AllowPublic:       false,
		UserOverrides:     map[string]string{},
		Categories:        []string{},
	}
}

type VirusTotalSettings struct {
	Revision          int64             `json:"revision"`
	Enabled           bool              `json:"enabled"`
	APIKeySecret      string            `json:"api_key_secret"`
	MaxFileMiB        int               `json:"max_file_mib"`
	RequestsPerMinute int               `json:"requests_per_minute"`
	DailyLimit        int               `json:"daily_limit"`
	MonthlyLimit      int               `json:"monthly_limit"`
	CacheHours        int               `json:"cache_hours"`
	AllowAdmin        bool              `json:"allow_admin"`
	AllowTrusted      bool              `json:"allow_trusted"`
	AllowPublic       bool              `json:"allow_public"`
	UserOverrides     map[string]string `json:"user_overrides"`
	Categories        []string          `json:"categories"`
}

func (s VirusTotalSettings) Validate() error {
	if s.Revision < 1 {
		return NewValidationError("VirusTotal settings have an invalid revision")
	}
	if s.APIKeySecret != "" && !networkSecret.MatchString(s.APIKeySecret) {
		return NewValidationError("Select a valid VirusTotal API key secret reference")
	}
	if s.MaxFileMiB < 1 || s.MaxFileMiB > VirusTotalMaxFileMiB {
		return NewValidationError("Maximum file size must be between 1 and 650 MB")
	}
	if s.RequestsPerMinute < 1 || s.RequestsPerMinute > 10000 {
		return NewValidationError("Requests per minute must be between 1 and 10000")
	}
	if s.DailyLimit < 0 || s.DailyLimit > 10000000 {
		return NewValidationError("Daily limit must be between 0 (unlimited) and 10000000")
	}
	if s.MonthlyLimit < 0 || s.MonthlyLimit > 100000000 {
		return NewValidationError("Monthly limit must be between 0 (unlimited) and 100000000")
	}
	if s.CacheHours < 0 || s.CacheHours > 720 {
		return NewValidationError("Cache retention must be between 0 (disabled) and 720 hours")
	}
	if len(s.UserOverrides) > 2048 {
		return NewValidationError("Too many per-user VirusTotal overrides")
	}
	for userID, mode := range s.UserOverrides {
		if !networkID.MatchString(userID) || (mode != "allow" && mode != "deny") {
			return NewValidationError("Each per-user VirusTotal override must be allow or deny")
		}
	}
	if len(s.Categories) > len(validVirusTotalCategories) {
		return NewValidationError("Invalid VirusTotal media category selection")
	}
	seen := make(map[string]struct{}, len(s.Categories))
	for _, cat := range s.Categories {
		if !slices.Contains(validVirusTotalCategories, cat) {
			return NewValidationError("Unknown media category in VirusTotal settings")
		}
		if _, dup := seen[cat]; dup {
			return NewValidationError("Duplicate media category in VirusTotal settings")
		}
		seen[cat] = struct{}{}
	}
	return nil
}

func (s VirusTotalSettings) MaxFileBytes() int64 {
	if s.MaxFileMiB <= 0 || s.MaxFileMiB > VirusTotalMaxFileMiB {
		return VirusTotalMaxFileBytes
	}
	return int64(s.MaxFileMiB) << 20
}

func (s VirusTotalSettings) AllowsActor(actor NetworkActor) bool {
	switch actor.Role {
	case NetworkAudienceAdmin:
		return s.AllowAdmin
	case NetworkAudienceTrusted:
		if actor.UserID != "" {
			switch s.UserOverrides[actor.UserID] {
			case "allow":
				return true
			case "deny":
				return false
			}
		}
		return s.AllowTrusted
	case NetworkAudiencePublic:
		return s.AllowPublic
	default:
		return false
	}
}

func NormalizeVirusTotalCategory(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "movie", "tv", "game", "software", "music", "book":
		return strings.ToLower(strings.TrimSpace(mediaType))
	case "", "torrent", "other":
		return "other"
	default:
		return "other"
	}
}

func (s VirusTotalSettings) AllowsCategory(mediaType string) bool {
	if len(s.Categories) == 0 {
		return true
	}
	return slices.Contains(s.Categories, NormalizeVirusTotalCategory(mediaType))
}

type VirusTotalQuotaStatus struct {
	MinuteUsed         int        `json:"minute_used"`
	MinuteLimit        int        `json:"minute_limit"`
	MinuteResetSeconds int        `json:"minute_reset_seconds"`
	DailyUsed          int        `json:"daily_used"`
	DailyLimit         int        `json:"daily_limit"`
	DailyResetAt       time.Time  `json:"daily_reset_at"`
	MonthlyUsed        int        `json:"monthly_used"`
	MonthlyLimit       int        `json:"monthly_limit"`
	MonthlyResetAt     time.Time  `json:"monthly_reset_at"`
	CooldownUntil      *time.Time `json:"cooldown_until,omitempty"`
	CooldownReason     string     `json:"cooldown_reason,omitempty"`
	AuthError          bool       `json:"auth_error,omitempty"`
	ActiveScans        int        `json:"active_scans"`
	MaxConcurrentScans int        `json:"max_concurrent_scans"`
	CachedVerdicts     int64      `json:"cached_verdicts"`
}

type VirusTotalStats struct {
	Malicious        int `json:"malicious"`
	Suspicious       int `json:"suspicious"`
	Undetected       int `json:"undetected"`
	Harmless         int `json:"harmless"`
	Timeout          int `json:"timeout"`
	ConfirmedTimeout int `json:"confirmed_timeout"`
	Failure          int `json:"failure"`
	TypeUnsupported  int `json:"type_unsupported"`
}

func (st VirusTotalStats) Clean() int {
	return max(0, st.Undetected) + max(0, st.Harmless)
}

func (st VirusTotalStats) Scanned() int {
	return max(0, st.Malicious) + max(0, st.Suspicious) + st.Clean()
}

func (st VirusTotalStats) Unscanned() int {
	return max(0, st.Timeout) + max(0, st.ConfirmedTimeout) + max(0, st.Failure) + max(0, st.TypeUnsupported)
}

func (st VirusTotalStats) Verdict() string {
	switch {
	case st.Malicious > 0:
		return "malicious"
	case st.Suspicious > 0:
		return "suspicious"
	case st.Scanned() > 0:
		return "clean"
	default:
		return "inconclusive"
	}
}

type VirusTotalReport struct {
	SHA256    string          `json:"sha256"`
	Filename  string          `json:"filename,omitempty"`
	FileSize  int64           `json:"file_size,omitempty"`
	Verdict   string          `json:"verdict"`
	Stats     VirusTotalStats `json:"stats"`
	ReportURL string          `json:"report_url,omitempty"`
	ScannedAt time.Time       `json:"scanned_at"`
	Cached    bool            `json:"cached,omitempty"`
}

type VirusTotalEligibility struct {
	Enabled           bool              `json:"enabled"`
	Allowed           bool              `json:"allowed"`
	Available         bool              `json:"available"`
	Code              string            `json:"code,omitempty"`
	Reason            string            `json:"reason,omitempty"`
	MaxBytes          int64             `json:"max_bytes,omitempty"`
	RetryAfterSeconds int               `json:"retry_after_seconds,omitempty"`
	CachedReport      *VirusTotalReport `json:"cached_report,omitempty"`
}

type VirusTotalScan struct {
	ID            string            `json:"id"`
	Status        string            `json:"status"`
	Filename      string            `json:"filename,omitempty"`
	FileSize      int64             `json:"file_size,omitempty"`
	BytesUploaded int64             `json:"bytes_uploaded,omitempty"`
	SHA256        string            `json:"sha256,omitempty"`
	Code          string            `json:"code,omitempty"`
	Message       string            `json:"message,omitempty"`
	Report        *VirusTotalReport `json:"report,omitempty"`
	StartedAt     time.Time         `json:"started_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
	CompletedAt   *time.Time        `json:"completed_at,omitempty"`
}
