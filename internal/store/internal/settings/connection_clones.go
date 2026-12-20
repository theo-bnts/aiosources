package settings

import (
	"maps"
	"slices"

	"github.com/theo-bnts/aiosources/internal/model"
)

func cloneNestedStringMap(in map[string]map[string]string) map[string]map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	for k, v := range in {
		out[k] = maps.Clone(v)
	}
	return out
}

func cloneNetworkSettings(n model.NetworkSettings) model.NetworkSettings {
	n.Proxies = slices.Clone(n.Proxies)
	n.Overrides = maps.Clone(n.Overrides)
	n.RoleRouting = cloneNestedStringMap(n.RoleRouting)
	n.UserRouting = cloneNestedStringMap(n.UserRouting)
	if n.Incoming != nil {
		inc := *n.Incoming
		inc.TrustedProxies = slices.Clone(inc.TrustedProxies)
		n.Incoming = &inc
	}
	if n.PublicLimits != nil {
		lim := *n.PublicLimits
		n.PublicLimits = &lim
	}
	return n
}

func cloneVirusTotalSettings(v model.VirusTotalSettings) model.VirusTotalSettings {
	v.UserOverrides = maps.Clone(v.UserOverrides)
	v.Categories = slices.Clone(v.Categories)
	return v
}
