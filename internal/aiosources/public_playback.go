package aiosources

import (
	"context"
	"net/url"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func (s *playbackService) PublicStreams(ctx context.Context, base, configuration, mediaType, id string, visitor *PublicInstallation) ([]stremio.Stream, error) {
	if visitor == nil {
		return nil, outbound.ErrAuth
	}
	if !validPublicKeys(visitor.Services) {
		access, err := s.access.visitorCredentialAccess(ctx, visitor)
		// A live instance-credential grant remains valid while no service is
		// configured. Return an empty result rather than invalidating its URL.
		if err != nil || !access.UseInstanceDebrid || len(visitor.Services) != 0 {
			return nil, outbound.ErrAuth
		}
	}
	return s.streams(ctx, base, configuration, mediaType, id, visitor)
}

type publicSource struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
}

func (s *playbackService) sealPublicSource(provider, source string) (string, error) {
	return s.sealVaultJSON("public-playback-v1", publicSource{provider, source})
}
func (s *playbackService) PublicPlaybackSource(ctx context.Context, value, service, mediaType, id string, visitor *PublicInstallation) (string, error) {
	if visitor == nil || visitor.Services[service] == "" || len(value) > 4096 || strings.Contains(value, "~") {
		return "", outbound.ErrAuth
	}
	var source publicSource
	if err := s.openVaultJSON("public-playback-v1", value, &source); err != nil {
		return "", model.ErrInvalid
	}
	return s.PublicPlayback(ctx, service, source.Provider, source.Source, mediaType, id, visitor)
}

// Public magnets never resolve administrator source credentials. A visitor's
// own announce is included only after the current uncached policy allows it.
func publicMagnet(rec model.AIORecord, announce string) string {
	magnet := "magnet:?xt=urn:btih:" + strings.ToLower(rec.Hash)
	if announce != "" {
		magnet += "&tr=" + strings.ReplaceAll(url.QueryEscape(announce), "+", "%20")
	}
	return magnet
}
