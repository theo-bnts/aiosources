package model

import (
	"slices"
	"time"
)

type LogEntry struct {
	ID         int64          `json:"id"`
	Level      string         `json:"level"`
	Title      string         `json:"title,omitempty"`
	Kind       string         `json:"kind"`
	Message    string         `json:"message"`
	ProviderID string         `json:"provider_id,omitempty"`
	Service    string         `json:"service,omitempty"`
	RunID      string         `json:"run_id,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	Data       map[string]any `json:"data,omitempty"`
}

type LogOptions struct {
	ListOptions
	Service string
	Scopes  []string
	Levels  []string
	From    *time.Time
	To      *time.Time
}

func ActivityLevels() []string {
	return []string{"debug", "info", "warn", "error"}
}

func IsActivityLevel(level string) bool { return slices.Contains(ActivityLevels(), level) }
