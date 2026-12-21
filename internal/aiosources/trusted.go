package aiosources

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

const trustedConnectionPurpose = "trusted-connection-v1"

func trustedVisitorID(visitor *PublicInstallation) string {
	if visitor != nil && visitor.Trusted != nil {
		return visitor.Trusted.UserID
	}
	return ""
}

// Trusted URLs carry account identity and choices, never instance credentials.
// Distinct authenticated encryption prevents use as a public visitor token.
type TrustedConnection struct {
	Version     int                        `json:"version"`
	UserID      string                     `json:"user"`
	Generation  int64                      `json:"generation"`
	Audience    string                     `json:"audience"`
	Feature     string                     `json:"feature"`
	Preferences model.StreamPreferences    `json:"preferences,omitempty"`
	Torznab     model.PublicTorznabOptions `json:"torznab,omitempty"`
	Catalog     model.PublicCatalogOptions `json:"catalog,omitempty"`
	Services    map[string]string          `json:"services,omitempty"`
	Announces   map[string]string          `json:"announces,omitempty"`
}

func (s *installations) CreateTrustedConnection(ctx context.Context, grant model.TrustedGrant, audience, feature string, prefs model.StreamPreferences, tz model.PublicTorznabOptions, catalog model.PublicCatalogOptions) (string, error) {
	return s.CreateTrustedConnectionWithCredentials(ctx, grant, audience, feature, prefs, tz, catalog, nil)
}

func (s *installations) CreateTrustedConnectionWithCredentials(ctx context.Context, grant model.TrustedGrant, audience, feature string, prefs model.StreamPreferences, tz model.PublicTorznabOptions, catalog model.PublicCatalogOptions, personal *PublicInstallation) (string, error) {
	user, err := s.DB.TrustedUser(ctx, grant)
	if err != nil {
		return "", trustedAccessError(err)
	}
	if feature != "credentials" && !user.Allows(feature) {
		return "", outbound.ErrAuth
	}
	if audience == "" || !ValidStreamPreferences(prefs) || !ValidPublicTorznabOptions(tz) || !store.ValidPublicCatalogOptions(catalog) {
		return "", model.ErrInvalid
	}
	if feature == "catalog" {
		catalog = store.NormalizePublicCatalogOptions(catalog)
		policy, e := s.DB.TrustedCatalogPolicy(ctx)
		if e != nil {
			return "", e
		}
		if _, e = store.ResolvePublicCatalogShare(policy, catalog); e != nil {
			return "", e
		}
	}
	value := TrustedConnection{Version: 1, UserID: user.ID, Generation: user.Generation, Audience: audience, Feature: feature}
	switch feature {
	case "stremio":
		value.Preferences = prefs
	case "torznab":
		value.Torznab = tz
	case "catalog":
		value.Catalog = catalog
	}
	if personal != nil {
		if personal.Trusted == nil || *personal.Trusted != grant || personal.Audience != audience {
			return "", outbound.ErrAuth
		}
		if err := s.personalCredentials(ctx, model.PublicAccess{CredentialPolicy: user.CredentialPolicy}, personal); err != nil {
			return "", err
		}
		if feature != "catalog" {
			value.Announces = personal.Announces
		}
		if feature != "torznab" && feature != "catalog" {
			value.Services = personal.Services
		}
	}
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	defer clear(data)
	if len(data) > 6000 {
		return "", model.ErrConfigurationLimit
	}
	sealed, err := s.Vault.Seal(trustedConnectionPurpose, data)
	if err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(sealed)
	if feature == "stremio" || feature == "torznab" {
		if err := s.CheckPublicConfigurationSize(ctx, feature, token); err != nil {
			return "", err
		}
	}
	return token, nil
}

func (s *installations) OpenTrustedConnection(ctx context.Context, audience, feature, token string) (TrustedConnection, error) {
	var value TrustedConnection
	if strings.TrimSpace(audience) == "" || len(token) < 32 || len(token) > MaxPublicInstallationSize {
		return value, outbound.ErrAuth
	}
	var prefs model.StreamPreferences
	var tz model.PublicTorznabOptions
	var err error
	override := strings.Contains(token, "~")
	if feature == "stremio" {
		token, prefs, err = InstallationPreferences(token)
	} else if feature == "torznab" {
		token, tz, err = PublicTorznabOptions(token)
	}
	if err != nil {
		return value, outbound.ErrAuth
	}
	if s.openVaultJSON(trustedConnectionPurpose, token, &value) != nil || value.Version != 1 || value.Feature != feature || value.Audience != audience {
		return value, outbound.ErrAuth
	}
	user, err := s.DB.TrustedUser(ctx, model.TrustedGrant{UserID: value.UserID, Generation: value.Generation})
	if err != nil {
		return value, trustedAccessError(err)
	}
	if feature != "credentials" && !user.Allows(feature) {
		return value, outbound.ErrAuth
	}
	if override {
		if feature == "stremio" {
			value.Preferences = prefs
		} else if feature == "torznab" {
			value.Torznab = tz
		}
	}
	return value, nil
}

func (s *installations) TrustedVisitor(ctx context.Context, grant model.TrustedGrant, audience, feature string, prefs model.StreamPreferences) (*PublicInstallation, error) {
	return s.TrustedVisitorWithCredentials(ctx, grant, audience, feature, prefs, nil, nil)
}
func (s *installations) TrustedVisitorWithCredentials(ctx context.Context, grant model.TrustedGrant, audience, feature string, prefs model.StreamPreferences, services, announces map[string]string) (*PublicInstallation, error) {
	user, err := s.DB.TrustedUser(ctx, grant)
	if err != nil {
		return nil, trustedAccessError(err)
	}
	if !user.Allows(feature) {
		return nil, outbound.ErrAuth
	}
	if !ValidStreamPreferences(prefs) {
		return nil, model.ErrInvalid
	}
	copy := grant
	visitor := &PublicInstallation{Trusted: &copy, Audience: audience, Generation: user.Generation, Preferences: prefs, Services: services, Announces: announces}
	if err = s.personalCredentials(ctx, model.PublicAccess{CredentialPolicy: user.CredentialPolicy}, visitor); err != nil {
		return nil, err
	}
	if err = s.resolveVisitorServices(ctx, visitor, user.CredentialPolicy); err != nil {
		clear(visitor.Services)
		clear(visitor.Announces)
		return nil, err
	}
	if !user.UseInstanceDebrid && (feature == "search" || feature == "trending" || feature == "browse" || feature == "stremio") && !validPublicKeys(visitor.Services) {
		clear(visitor.Services)
		clear(visitor.Announces)
		return nil, outbound.ErrAuth
	}
	return visitor, nil
}

func (s *installations) visitorAccess(ctx context.Context, visitor *PublicInstallation, feature string) (model.PublicAccess, error) {
	if visitor != nil && visitor.Trusted != nil {
		user, err := s.DB.TrustedUser(ctx, *visitor.Trusted)
		if err != nil {
			return model.PublicAccess{}, trustedAccessError(err)
		}
		if feature != "credentials" && !user.Allows(feature) {
			return model.PublicAccess{}, outbound.ErrAuth
		}
		return model.PublicAccess{CredentialPolicy: user.CredentialPolicy, Enabled: true, TrendingEnabled: user.TrendingEnabled, SearchEnabled: user.SearchEnabled, SeedersEnabled: user.SeedersEnabled, StremioEnabled: user.StremioEnabled, TorznabEnabled: user.TorznabEnabled, CatalogEnabled: user.CatalogEnabled, Generation: user.Generation}, nil
	}
	return s.DB.PublicAccessCached(ctx)
}

func (s *installations) TrustedSources(ctx context.Context, grant model.TrustedGrant) ([]PublicPrivateSource, error) {
	_, err := s.DB.TrustedUser(ctx, grant)
	if err != nil {
		return nil, trustedAccessError(err)
	}
	items := []PublicPrivateSource{}
	for id, name := range s.sourceNames() {
		items = append(items, PublicPrivateSource{ID: id, Name: name})
	}
	sort.Slice(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	return items, nil
}

func (s *installations) TrustedPrivateSources(ctx context.Context, grant model.TrustedGrant) ([]PublicPrivateSource, error) {
	user, err := s.DB.TrustedUser(ctx, grant)
	if err != nil {
		return nil, trustedAccessError(err)
	}
	if user.UseInstanceAnnounces {
		return []PublicPrivateSource{}, nil
	}
	config, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return nil, err
	}
	return s.publicPrivateSources(config)
}

// Only a revoked grant is an authentication failure. Timeouts and database
// failures must leave a valid browser session intact.
func trustedAccessError(err error) error {
	if errors.Is(err, store.ErrAuthentication) {
		return outbound.ErrAuth
	}
	return err
}
