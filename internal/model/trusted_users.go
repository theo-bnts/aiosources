package model

import "time"

// Trusted users consume the catalog using the selected credential policy. These
// permissions never authorize administration, definitions or secret values.
type TrustedPermissions struct {
	CredentialPolicy
	TrendingEnabled bool `json:"trending_enabled"`
	SeedersEnabled  bool `json:"seeders_enabled"`
	SearchEnabled   bool `json:"search_enabled"`
	StremioEnabled  bool `json:"stremio_enabled"`
	TorznabEnabled  bool `json:"torznab_enabled"`
	CatalogEnabled  bool `json:"catalog_enabled"`
	AlertsEnabled   bool `json:"alerts_enabled"`
}

func (p TrustedPermissions) Allows(feature string) bool {
	switch feature {
	case "trending":
		return p.TrendingEnabled
	case "search":
		return p.SearchEnabled
	case "browse":
		return p.SearchEnabled || p.TrendingEnabled
	case "stremio":
		return p.StremioEnabled
	case "torznab":
		return p.TorznabEnabled
	case "catalog":
		return p.CatalogEnabled
	case "alerts":
		return p.AlertsEnabled
	}
	return false
}

// Server-owned fields are left out when empty: a saved form need not send them.
type TrustedUser struct {
	TrustedPermissions
	ID           string    `json:"id,omitempty" form:"optional"`
	Email        string    `json:"email"`
	Enabled      bool      `json:"enabled"`
	ActiveAlerts int64     `json:"active_alerts,omitempty" form:"optional"` // Only counted in the account list.
	Revision     int64     `json:"revision"`
	Generation   int64     `json:"-"`
	CreatedAt    time.Time `json:"created_at,omitzero" form:"optional"`
	UpdatedAt    time.Time `json:"updated_at,omitzero" form:"optional"`
}

// A grant is constructed inside the server after verifying a session or an
// authenticated encrypted connection. It is never decoded from an API body.
type TrustedGrant struct {
	UserID     string
	Generation int64
}
