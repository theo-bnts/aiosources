package aiosources

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

type installations struct {
	*serviceRuntime
}

const publicInstallationPurpose = "public-installation-v1"

// MaxPublicInstallationSize bounds encrypted links and setup request bodies.
const MaxPublicInstallationSize = 8192

type PublicProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Adding a provider requires an adapter; unrecognized URL fields never become endpoints.
var PublicProviders = func() []PublicProvider {
	providers := []PublicProvider{}
	for _, provider := range model.DebridProviders() {
		providers = append(providers, PublicProvider{provider.ID, provider.Name})
	}
	return providers
}()

type PublicInstallation struct {
	Trusted           *model.TrustedGrant     `json:"-"`
	Preferences       model.StreamPreferences `json:"-"`
	Version           int                     `json:"version"`
	Generation        int64                   `json:"generation"`
	StremioGeneration int64                   `json:"stremio_generation,omitempty"`
	Audience          string                  `json:"audience"`
	Services          map[string]string       `json:"services"`
	Announces         map[string]string       `json:"announces,omitempty"`
}

// origin names who made a request in the Stremio and operation histories.
// A request without a visitor keeps the given administrator value.
func (v *PublicInstallation) origin(administrator string) string {
	switch {
	case v == nil:
		return administrator
	case v.Trusted != nil:
		return "trusted"
	default:
		return "public"
	}
}

// This list contains source names, never a source definition or secret
// reference. Unclassified sources are private, as in playback and the settings UI.
type PublicPrivateSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// validSources names every valid source definition, sorted for display.
func (s *installations) validSources() ([]PublicPrivateSource, error) {
	out := []PublicPrivateSource{}
	if s.sources == nil {
		return out, nil
	}
	sources, err := s.sources.List()
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		if source.Valid {
			name := strings.TrimSpace(source.Name)
			if name == "" {
				name = source.ID
			}
			out = append(out, PublicPrivateSource{ID: source.ID, Name: name})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a == b {
			return out[i].ID < out[j].ID
		}
		return a < b
	})
	return out, nil
}

func (s *installations) publicPrivateSources(c model.AIOConfig) ([]PublicPrivateSource, error) {
	sources, err := s.validSources()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(sources, func(source PublicPrivateSource) bool {
		tracker, configured := c.Trackers[source.ID]
		return configured && !tracker.Private
	}), nil
}

// PublicSources returns source names for enabled public features, never definitions.
func (s *installations) PublicSources(ctx context.Context) ([]PublicPrivateSource, error) {
	access, err := s.DB.PublicAccessCached(ctx)
	if err != nil {
		return nil, err
	}
	if !access.Enabled {
		return nil, nil
	}
	return s.validSources()
}

func (s *installations) PublicPrivateSources(ctx context.Context) ([]PublicPrivateSource, error) {
	access, err := s.DB.PublicAccessCached(ctx)
	if err != nil {
		return nil, err
	}
	if !access.Enabled {
		return nil, nil
	}
	c, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return nil, err
	}
	sources, err := s.publicPrivateSources(c)
	if err != nil {
		// The optional list cannot authorize an uncached download when source
		// definitions are unavailable. Keep cached-only setup usable, as in
		// visitorAnnounces; validation of supplied announces still fails closed.
		return nil, nil
	}
	return sources, nil
}

func validPublicAnnounces(announces map[string]string) bool {
	for source, value := range announces {
		if source == "" || validateAnnounce(value) != nil {
			return false
		}
	}
	return true
}

func (s *installations) validatePublicAnnounces(ctx context.Context, access model.PublicAccess, announces map[string]string) error {
	if len(announces) == 0 {
		return nil
	}
	if !validPublicAnnounces(announces) {
		return model.ErrInvalid
	}
	c, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return err
	}
	sources, err := s.publicPrivateSources(c)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, source := range sources {
		allowed[source.ID] = true
	}
	for source := range announces {
		if !allowed[source] {
			return model.ErrInvalid
		}
	}
	return nil
}

// Re-read permissions for every stream/playback request. Instance credentials
// are resolved only under a live grant; encrypted URLs never carry their values.
func (s *installations) visitorAnnounces(ctx context.Context, c model.AIOConfig, visitor *PublicInstallation) (map[string]string, error) {
	if visitor == nil {
		return nil, nil
	}
	var access model.PublicAccess
	var err error
	if visitor.Trusted == nil {
		access, err = s.DB.PublicAccessCached(ctx)
		if err != nil {
			return nil, err
		}
		// A bare-hash cache lookup requires no tracker credentials at all.
		if !access.UseInstanceAnnounces && len(visitor.Announces) == 0 {
			return nil, nil
		}
		if !access.Enabled || access.Generation != visitor.Generation {
			return nil, outbound.ErrAuth
		}
	} else {
		access, err = s.visitorCredentialAccess(ctx, visitor)
		if err != nil {
			return nil, err
		}
	}
	if access.UseInstanceAnnounces {
		announces := map[string]string{}
		for id, tracker := range c.Trackers {
			value, e := s.trackerAnnounce(ctx, tracker)
			if e != nil {
				clear(announces)
				return nil, e
			}
			if value != "" {
				announces[id] = value
			}
		}
		return announces, nil
	}
	if !validPublicAnnounces(visitor.Announces) {
		return nil, outbound.ErrAuth
	}
	if len(visitor.Announces) == 0 {
		return nil, nil
	}
	return s.filterPersonalAnnounces(c, visitor.Announces), nil
}

func validPublicKeys(keys map[string]string) bool {
	if len(keys) == 0 || len(keys) > len(PublicProviders) {
		return false
	}
	for service, key := range keys {
		supported := false
		for _, p := range PublicProviders {
			supported = supported || service == p.ID
		}
		if !supported || len(key) < 8 || len(key) > 512 || (service == "alldebrid" && debrid.AllDebridDemoKey(key)) {
			return false
		}
		for _, c := range key {
			if c < 33 || c > 126 {
				return false
			}
		}
	}
	return true
}
func (s *installations) CreatePublicInstallation(ctx context.Context, audience string, keys, announces map[string]string) (string, error) {
	return s.createPublicInstallation(ctx, audience, keys, announces, true)
}

// Search uses the same credential policy without granting an addon connection
// when Stremio has been disabled independently.
func (s *installations) CreatePublicSearchCredential(ctx context.Context, audience string, keys, announces map[string]string) (string, error) {
	return s.createPublicInstallation(ctx, audience, keys, announces, false)
}

func (s *installations) createPublicInstallation(ctx context.Context, audience string, keys, announces map[string]string, stremio bool) (string, error) {
	access, err := s.DB.PublicAccess(ctx)
	if err != nil {
		return "", err
	}
	allowsCredentials := access.Allows("browse") || access.Allows("stremio") || access.Allows("torznab")
	if !access.Enabled || stremio && !access.StremioEnabled || !stremio && !allowsCredentials {
		return "", model.ErrNotFound
	}
	missingKeys := !access.UseInstanceDebrid && !validPublicKeys(keys) && (stremio || len(announces) == 0)
	if missingKeys || len(keys) > 0 && !validPublicKeys(keys) || audience == "" {
		return "", model.ErrInvalid
	}
	if err = s.validatePublicAnnounces(ctx, access, announces); err != nil {
		return "", err
	}
	if !access.UseInstanceDebrid && len(keys) > 0 {
		if err = s.validateServiceKeys(ctx, keys); err != nil {
			return "", err
		}
	}
	// Provider validation may take seconds. Do not create a new link after public
	// access or the optional source permission was withdrawn during those calls.
	latest, err := s.DB.PublicAccess(ctx)
	if err != nil {
		return "", err
	}
	if !latest.Enabled || latest.Generation != access.Generation {
		return "", model.ErrNotFound
	}
	latestAllowsCredentials := latest.Allows("browse") || latest.Allows("stremio") || latest.Allows("torznab")
	if stremio && (!latest.StremioEnabled || latest.StremioGeneration != access.StremioGeneration) || !stremio && !latestAllowsCredentials {
		return "", model.ErrNotFound
	}
	if err = s.validatePublicAnnounces(ctx, latest, announces); err != nil {
		return "", err
	}
	if access.UseInstanceDebrid {
		keys = nil
	}
	if access.UseInstanceAnnounces {
		announces = nil
	}
	installation := PublicInstallation{Version: 1, Generation: access.Generation, StremioGeneration: -1, Audience: audience, Services: keys, Announces: announces}
	if stremio {
		installation.StremioGeneration = access.StremioGeneration
	}
	return s.sealPublicInstallation(ctx, installation)
}

// Old installation links had no protocol counter. They remain valid only until
// the first Stremio policy change. Browser credentials deliberately ignore it.
func (s *installations) CheckPublicStremio(ctx context.Context, visitor *PublicInstallation) error {
	if visitor != nil && visitor.Trusted != nil {
		_, err := s.visitorAccess(ctx, visitor, "stremio")
		return err
	}
	access, err := s.DB.PublicAccessCached(ctx)
	if err != nil {
		return err
	}
	if visitor == nil || !access.Enabled || !access.StremioEnabled || visitor.Generation != access.Generation ||
		visitor.StremioGeneration != access.StremioGeneration && !(visitor.StremioGeneration == 0 && access.StremioGeneration == 1) {
		return outbound.ErrAuth
	}
	return nil
}

func (s *installations) sealPublicInstallation(ctx context.Context, installation PublicInstallation) (string, error) {
	configuration, err := s.sealVaultJSON(publicInstallationPurpose, installation)
	if err != nil {
		return "", err
	}
	if err := s.CheckPublicConfigurationSize(ctx, "stremio", configuration); err != nil {
		return "", err
	}
	return configuration, nil
}

func (s *installations) CheckPublicConfigurationSize(ctx context.Context, format, configuration string) error {
	if format != "stremio" && format != "torznab" {
		return model.ErrInvalid
	}
	limit, err := s.DB.Runtime.RuntimeValue(ctx, "payloads", "public_"+format+"_bytes")
	if err != nil {
		return err
	}
	if len(configuration) > limit {
		return model.ErrConfigurationLimit
	}
	return nil
}

func (s *installations) OpenPublicInstallation(ctx context.Context, audience, value string) (*PublicInstallation, error) {
	visitor, err := s.openPublicCredential(ctx, audience, value, true)
	if err != nil {
		return nil, err
	}
	access, err := s.visitorCredentialAccess(ctx, visitor)
	if err == nil {
		err = s.resolveVisitorServices(ctx, visitor, access.CredentialPolicy)
	}
	if err != nil {
		clear(visitor.Services)
		clear(visitor.Announces)
		return nil, err
	}
	return visitor, nil
}

func (s *installations) openPublicCredential(ctx context.Context, audience, value string, requireServices bool) (*PublicInstallation, error) {
	if strings.TrimSpace(audience) == "" || len(value) < 32 || len(value) > MaxPublicInstallationSize {
		return nil, outbound.ErrAuth
	}
	access, err := s.DB.PublicAccessCached(ctx)
	if err != nil {
		return nil, err
	}
	if !access.Enabled {
		return nil, outbound.ErrAuth
	}
	credential, preferences, err := InstallationPreferences(value)
	if err != nil {
		return nil, outbound.ErrAuth
	}
	var out PublicInstallation
	if s.openVaultJSON(publicInstallationPurpose, credential, &out) != nil || out.Version != 1 || out.Generation != access.Generation || out.Audience != audience || (requireServices && !access.UseInstanceDebrid || len(out.Services) > 0) && !validPublicKeys(out.Services) || !validPublicAnnounces(out.Announces) {
		clear(out.Services)
		clear(out.Announces)
		return nil, outbound.ErrAuth
	}
	out.Preferences = preferences
	return &out, nil
}
