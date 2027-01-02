package aiosources

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

const publicTorznabPurpose = "public-torznab-v1"
const MaxPublicTorznabSize = 6000 // Reserve space for standard client query parameters.

type PublicTorznabInstallation struct {
	Trusted            *model.TrustedGrant        `json:"-"`
	Version            int                        `json:"version"`
	Generation         int64                      `json:"generation"`
	ProtocolGeneration int64                      `json:"protocol_generation"`
	Audience           string                     `json:"audience"`
	Announces          map[string]string          `json:"announces,omitempty"`
	Options            model.PublicTorznabOptions `json:"-"`
	Access             model.PublicAccess         `json:"-"`
}

func ValidPublicTorznabOptions(o model.PublicTorznabOptions) bool {
	cache := model.TorznabPreferences{ResultPreferences: o.ResultPreferences, Services: o.Services, CachedOnly: o.CachedOnly}
	if !model.ValidStreamPreferences(model.StreamPreferences{Sources: o.Sources}) || !cache.Valid() || len(o.MediaTypes) > 9 {
		return false
	}
	for i, m := range o.MediaTypes {
		if !slices.Contains([]string{"movie", "tv", "book", "ebook", "audiobook", "game", "software", "music", "other"}, m) || slices.Contains(o.MediaTypes[:i], m) {
			return false
		}
	}
	b, err := json.Marshal(o)
	return err == nil && len(b) <= 4096
}

func (s *installations) CreatePublicTorznab(ctx context.Context, audience string, options model.PublicTorznabOptions, announces map[string]string) (string, error) {
	access, err := s.DB.PublicAccess(ctx)
	if err != nil {
		return "", err
	}
	if !access.Enabled || !access.TorznabEnabled {
		return "", model.ErrNotFound
	}
	if audience == "" || !ValidPublicTorznabOptions(options) {
		return "", model.ErrInvalid
	}
	if err = s.validatePublicAnnounces(ctx, announces); err != nil {
		return "", err
	}
	key, err := s.sealVaultJSON(publicTorznabPurpose, PublicTorznabInstallation{Version: 1, Generation: access.Generation, ProtocolGeneration: access.TorznabGeneration, Audience: audience, Announces: announces, Options: options})
	if err != nil {
		return "", err
	}
	configuration, err := WithPublicTorznabOptions(key, options)
	if err != nil {
		return "", err
	}
	if err := s.CheckPublicConfigurationSize(ctx, "torznab", configuration); err != nil {
		return "", err
	}
	return configuration, nil
}

func (s *installations) OpenPublicTorznab(ctx context.Context, audience, value string) (*PublicTorznabInstallation, error) {
	if strings.TrimSpace(audience) == "" || len(value) < 32 || len(value) > MaxPublicTorznabSize {
		return nil, outbound.ErrAuth
	}
	access, err := s.DB.PublicAccessCached(ctx)
	if err != nil {
		return nil, err
	}
	if !access.Enabled || !access.TorznabEnabled {
		return nil, outbound.ErrAuth
	}
	credential, options, err := PublicTorznabOptions(value)
	if err != nil {
		return nil, outbound.ErrAuth
	}
	var v PublicTorznabInstallation
	if s.openVaultJSON(publicTorznabPurpose, credential, &v) != nil || v.Version != 1 || v.Generation != access.Generation || v.ProtocolGeneration != access.TorznabGeneration || v.Audience != audience || !validPublicAnnounces(v.Announces) {
		clear(v.Announces)
		return nil, outbound.ErrAuth
	}
	v.Options = options
	v.Access = access
	return &v, nil
}

func (s *installations) PublicTorznabPolicy(ctx context.Context, v *PublicTorznabInstallation) (store.TorznabVisibility, map[string]string, error) {
	if v == nil {
		return store.TorznabVisibility{}, nil, outbound.ErrAuth
	}
	c, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return store.TorznabVisibility{}, nil, err
	}
	announces, err := s.visitorAnnounces(ctx, c, &PublicInstallation{Generation: v.Generation, Announces: v.Announces, Trusted: v.Trusted})
	if err != nil {
		return store.TorznabVisibility{}, nil, err
	}
	policy := store.TorznabVisibility{
		Public:          true,
		CacheAfter:      time.Now().Add(-time.Duration(c.CacheMinutes) * time.Minute),
		UncachedSources: uncachedAccessibleSources(c, announces),
	}
	return policy, announces, nil
}

func (s *installations) ValidatePublicTorznab(ctx context.Context, v *PublicTorznabInstallation) error {
	if v != nil && v.Trusted != nil {
		_, err := s.visitorAccess(ctx, &PublicInstallation{Trusted: v.Trusted}, "torznab")
		return err
	}
	access, err := s.DB.PublicAccessCached(ctx)
	if err != nil {
		return err
	}
	if !access.Enabled || !access.TorznabEnabled || v == nil || access.Generation != v.Generation || access.TorznabGeneration != v.ProtocolGeneration {
		return outbound.ErrAuth
	}
	return nil
}

// Filters share the Stremio URL convention. Only personal credentials are
// sealed; changing preferences never requires resubmitting an announce URL.
func WithPublicTorznabOptions(credential string, options model.PublicTorznabOptions) (string, error) {
	if !ValidPublicTorznabOptions(options) {
		return "", model.ErrInvalid
	}
	if len(options.Sources) == 0 && len(options.MediaTypes) == 0 && len(options.Services) == 0 && !options.CachedOnly && options.ResultPreferences.Empty() {
		return credential, nil
	}
	data, err := json.Marshal(options)
	if err != nil {
		return "", err
	}
	value := credential + "~v1~" + base64.RawURLEncoding.EncodeToString(data)
	if len(value) > MaxPublicTorznabSize {
		return "", model.ErrInvalid
	}
	return value, nil
}
func PublicTorznabOptions(value string) (string, model.PublicTorznabOptions, error) {
	// Installed links cannot be migrated. Those created up to 2.8 may limit
	// cached results separately, and must keep working with the same limit.
	var link struct {
		model.PublicTorznabOptions
		MaxCached int `json:"max_cached"`
	}
	parts := strings.Split(value, "~")
	if len(parts) == 1 {
		return value, link.PublicTorznabOptions, nil
	}
	if len(parts) != 3 || parts[0] == "" || parts[1] != "v1" || !decodeVersionedURLJSON(parts[2], &link) {
		return "", model.PublicTorznabOptions{}, model.ErrInvalid
	}
	options := link.PublicTorznabOptions
	if options.CachedOnly && link.MaxCached != 0 {
		options.MaxResults = link.MaxCached
	}
	if !ValidPublicTorznabOptions(options) {
		return "", options, model.ErrInvalid
	}
	return parts[0], options, nil
}
