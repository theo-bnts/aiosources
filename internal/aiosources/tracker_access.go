package aiosources

import (
	"context"
	"net/netip"
	"slices"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

// seederAccess captures which tracker announce credentials a request may use
// and whether private scrape results may read/write the shared instance cache.
// Personal visitor announces stay strictly in memory and never read or write
// administrator-scoped rows in PostgreSQL.
type seederAccess struct {
	announces        map[string]string
	persistPrivateDB bool
}

func (a *seederAccess) close() {
	if a != nil {
		clear(a.announces)
	}
}

func privateSeederScope(provider, announceURL string) string {
	return "private:" + provider + ":" + fingerprint(announceURL)
}

func (s *trackerService) trackerIPAllowed(ip netip.Addr) bool {
	if s != nil && s.trackerAllowIP != nil {
		return s.trackerAllowIP(ip)
	}
	return outbound.AllowPublicIP(ip)
}

func (s *trackerService) publicTrackers() []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s.PublicTrackers)
}

// A nil access disables both cached counts and live lookups, including public trackers.
func (s *trackerService) catalogSeederAccess(ctx context.Context, c model.AIOConfig, visitor *PublicInstallation, rows []store.CatalogRecord, skip bool) (*seederAccess, error) {
	if skip || len(rows) == 0 {
		return nil, nil
	}
	providers := make(map[string]bool, len(rows))
	for _, row := range rows {
		providers[row.Provider] = true
	}
	return s.resolveSeederAccess(ctx, c, visitor, providers)
}

// resolveSeederAccess resolves only the announce credentials permitted for the
// caller. When providers is non-empty, only those private sources are resolved.
// Invalid or rotated secrets skip that provider cleanly instead of failing Search.
func (s *trackerService) resolveSeederAccess(ctx context.Context, c model.AIOConfig, visitor *PublicInstallation, providers map[string]bool) (*seederAccess, error) {
	resolveInstance := func() *seederAccess {
		announces := map[string]string{}
		for id, tracker := range c.Trackers {
			if !tracker.Private || tracker.AnnounceSecret == "" {
				continue
			}
			if len(providers) > 0 && !providers[id] {
				continue
			}
			value, err := s.access.trackerAnnounce(ctx, tracker)
			if err != nil || value == "" {
				continue
			}
			announces[id] = value
		}
		return &seederAccess{announces: announces, persistPrivateDB: true}
	}
	if visitor == nil {
		return resolveInstance(), nil
	}
	var access model.PublicAccess
	var err error
	if visitor.Trusted == nil {
		access, err = s.DB.PublicAccessCached(ctx)
		if err != nil {
			return nil, err
		}
		if !access.Enabled || access.Generation != visitor.Generation {
			return nil, outbound.ErrAuth
		}
	} else {
		access, err = s.access.visitorCredentialAccess(ctx, visitor)
		if err != nil {
			return nil, err
		}
	}
	if access.UseInstanceAnnounces {
		return resolveInstance(), nil
	}
	if len(visitor.Announces) == 0 {
		return &seederAccess{announces: map[string]string{}, persistPrivateDB: false}, nil
	}
	if !validPublicAnnounces(visitor.Announces) {
		return nil, outbound.ErrAuth
	}
	filtered := s.access.filterPersonalAnnounces(c, visitor.Announces)
	if len(providers) > 0 {
		for id := range filtered {
			if !providers[id] {
				delete(filtered, id)
			}
		}
	}
	return &seederAccess{announces: filtered, persistPrivateDB: false}, nil
}

// dbSeederScopes builds the provider -> scope map safe to pass to SQL queries.
// Private scopes are included ONLY when the caller is authorized for instance
// announces; personal visitor announces are never queried from PostgreSQL.
func dbSeederScopes(c model.AIOConfig, access *seederAccess) map[string]string {
	scopes := map[string]string{}
	for id, tracker := range c.Trackers {
		if !tracker.Private {
			scopes[id] = "public"
		}
	}
	if access != nil && access.persistPrivateDB {
		for id, announce := range access.announces {
			if announce == "" {
				continue
			}
			if tracker, configured := c.Trackers[id]; !configured || tracker.Private {
				scopes[id] = privateSeederScope(id, announce)
			}
		}
	}
	return scopes
}
