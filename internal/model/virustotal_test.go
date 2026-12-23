package model

import "testing"

func TestVirusTotalSettingsValidationAndPolicy(t *testing.T) {
	cfg := VirusTotalSettings{Revision: 1, MaxFileMiB: VirusTotalMaxFileMiB, RequestsPerMinute: 4, DailyLimit: 500, MonthlyLimit: 15500, CacheHours: 168}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default settings invalid: %v", err)
	}
	if cfg.MaxFileBytes() != VirusTotalMaxFileBytes {
		t.Fatalf("unexpected max bytes: %d", cfg.MaxFileBytes())
	}
	cfg.AllowAdmin = true
	cfg.AllowTrusted = false
	cfg.AllowPublic = false
	cfg.UserOverrides = map[string]string{"alice": "allow", "bob": "deny"}
	cfg.Categories = []string{"software", "book"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	if !cfg.AllowsActor(NetworkActor{Role: NetworkAudienceAdmin}) {
		t.Fatal("admin should be allowed")
	}
	if !cfg.AllowsActor(NetworkActor{Role: NetworkAudienceTrusted, UserID: "alice"}) {
		t.Fatal("alice override allow failed")
	}
	if cfg.AllowsActor(NetworkActor{Role: NetworkAudienceTrusted, UserID: "carol"}) {
		t.Fatal("carol should inherit trusted=false")
	}
	cfg.AllowTrusted = true
	if cfg.AllowsActor(NetworkActor{Role: NetworkAudienceTrusted, UserID: "bob"}) {
		t.Fatal("bob override deny failed")
	}
	if !cfg.AllowsCategory("software") || cfg.AllowsCategory("movie") {
		t.Fatal("category filter failed")
	}
	bad := cfg
	bad.MaxFileMiB = 651
	if bad.Validate() == nil {
		t.Fatal("accepted file size above 650 MB")
	}
	bad = cfg
	bad.UserOverrides = map[string]string{"alice": "maybe"}
	if bad.Validate() == nil {
		t.Fatal("accepted invalid user override mode")
	}
	if (VirusTotalStats{Undetected: 60, Harmless: 4}).Verdict() != "clean" {
		t.Fatal("expected clean verdict")
	}
	if (VirusTotalStats{Undetected: 60, Suspicious: 1}).Verdict() != "suspicious" {
		t.Fatal("expected suspicious verdict")
	}
	if (VirusTotalStats{Undetected: 60, Malicious: 2, Suspicious: 1}).Verdict() != "malicious" {
		t.Fatal("expected malicious verdict")
	}
	if (VirusTotalStats{Timeout: 5}).Verdict() != "inconclusive" {
		t.Fatal("expected inconclusive verdict")
	}
}
