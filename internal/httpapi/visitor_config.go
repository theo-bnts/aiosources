package httpapi

import (
	"context"
	"slices"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
)

// Optional fields preserve the distinction between an undisclosed setting and
// an explicitly disabled feature or an empty list of permitted sources.
type visitorConfig struct {
	Enabled              bool                              `json:"enabled"`
	Trusted              bool                              `json:"trusted,omitempty"`
	CredentialScope      string                            `json:"credential_scope,omitempty"`
	ConnectionReady      *bool                             `json:"connection_ready,omitempty"`
	UseInstanceDebrid    bool                              `json:"use_instance_debrid"`
	UseInstanceAnnounces bool                              `json:"use_instance_announces"`
	Providers            []aiosources.PublicProvider       `json:"providers"`
	StremioEnabled       bool                              `json:"stremio_enabled"`
	TorznabEnabled       bool                              `json:"torznab_enabled"`
	TrendingEnabled      bool                              `json:"trending_enabled"`
	SearchEnabled        bool                              `json:"search_enabled"`
	CatalogEnabled       bool                              `json:"catalog_enabled"`
	SeedersEnabled       bool                              `json:"seeders_enabled"`
	AlertsEnabled        *bool                             `json:"alerts_enabled,omitempty"`
	AutoSeeders          *bool                             `json:"auto_seeders,omitempty"`
	Sources              *[]aiosources.PublicPrivateSource `json:"sources,omitempty"`
	PrivateSources       *[]aiosources.PublicPrivateSource `json:"private_sources,omitempty"`
	*catalogAccess
}

type catalogAccess struct {
	CatalogLinkReady bool                             `json:"catalog_link_ready"`
	CatalogFields    []string                         `json:"catalog_fields"`
	CatalogRevision  int64                            `json:"catalog_revision"`
	CatalogEntities  model.CatalogEntities            `json:"catalog_entities"`
	CatalogSources   []aiosources.PublicPrivateSource `json:"catalog_sources"`
}

func (s *server) populateCatalogPolicyConfig(ctx context.Context, info *visitorConfig, sources []aiosources.PublicPrivateSource) error {
	var (
		policy model.PublicCatalogPolicy
		err    error
	)
	if info.Trusted {
		policy, err = s.options.Store.TrustedCatalogPolicy(ctx)
	} else {
		policy, err = s.options.Store.PublicCatalogPolicy(ctx)
	}
	if err != nil {
		return err
	}
	permitted := []aiosources.PublicPrivateSource{}
	for _, source := range sources {
		if len(policy.Sources) == 0 || slices.Contains(policy.Sources, source.ID) {
			permitted = append(permitted, source)
		}
	}
	info.catalogAccess = &catalogAccess{
		CatalogLinkReady: s.sharingPublicURL() != "",
		CatalogFields:    policy.Fields,
		CatalogRevision:  policy.Revision,
		CatalogEntities:  policy.CatalogEntities,
		CatalogSources:   permitted,
	}
	return nil
}
