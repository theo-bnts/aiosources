package aiosources

import (
	"context"
	"net/netip"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

// seederAccess lists the announce URLs a request may use for seeder checks, by
// source.
type seederAccess struct {
	announces map[string]seederAnnounce
}

// seederAnnounce tells the instance's own URLs, whose counts are shared through
// PostgreSQL, from a visitor's personal URL, whose counts stay in memory.
type seederAnnounce struct {
	url      string
	instance bool
}

func (a *seederAccess) close() {
	if a != nil {
		clear(a.announces)
	}
}

func seederScope(provider, announceURL string) string {
	return "source:" + provider + ":" + fingerprint(announceURL)
}

func (s *trackerService) trackerIPAllowed(ip netip.Addr) bool {
	if s != nil && s.trackerAllowIP != nil {
		return s.trackerAllowIP(ip)
	}
	return outbound.AllowPublicIP(ip)
}

// A nil access disables both cached counts and live lookups.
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

// resolveSeederAccess resolves only the announce URLs permitted for the caller:
// those of public sources serve everyone, those of private sources follow the
// credential policy. When providers is non-empty, only those sources are
// resolved. Invalid or rotated secrets skip that provider cleanly instead of
// failing Search.
func (s *trackerService) resolveSeederAccess(ctx context.Context, c model.AIOConfig, visitor *PublicInstallation, providers map[string]bool) (*seederAccess, error) {
	requested := func(id string) bool { return len(providers) == 0 || providers[id] }
	announces := map[string]seederAnnounce{}
	instancePrivate := visitor == nil
	if visitor != nil {
		access, err := s.access.visitorCredentialAccess(ctx, visitor)
		if err != nil {
			return nil, err
		}
		instancePrivate = access.UseInstanceAnnounces
		if !instancePrivate {
			if !validPublicAnnounces(visitor.Announces) {
				return nil, outbound.ErrAuth
			}
			for id, value := range s.access.filterPersonalAnnounces(c, visitor.Announces) {
				if requested(id) {
					announces[id] = seederAnnounce{url: value}
				}
			}
		}
	}
	for id, tracker := range c.Trackers {
		if !requested(id) || (tracker.Private && !instancePrivate) {
			continue
		}
		value, err := s.access.announceURL(ctx, tracker)
		if err != nil || value == "" {
			continue
		}
		announces[id] = seederAnnounce{url: value, instance: true}
	}
	return &seederAccess{announces: announces}, nil
}

// dbSeederScopes builds the provider -> scope map safe to pass to SQL queries.
// Personal visitor announces are never queried from PostgreSQL.
func dbSeederScopes(access *seederAccess) map[string]string {
	scopes := map[string]string{}
	for id, announce := range access.announces {
		if announce.instance {
			scopes[id] = seederScope(id, announce.url)
		}
	}
	return scopes
}
