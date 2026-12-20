package settings

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Connections) NetworkSettingsCached(ctx context.Context) (model.NetworkSettings, error) {
	value, err := s.networkCache.Get(ctx, time.Second, s.NetworkSettings)
	if err != nil {
		return model.NetworkSettings{}, err
	}
	return cloneNetworkSettings(value), nil
}

func cleanScopedRouting(input map[string]map[string]string) map[string]map[string]string {
	out := map[string]map[string]string{}
	for scope, routes := range input {
		if len(routes) == 0 {
			continue
		}
		cleaned := map[string]string{}
		for target, route := range routes {
			if route != "" {
				cleaned[target] = route
			}
		}
		if len(cleaned) > 0 {
			out[scope] = cleaned
		}
	}
	return out
}

func (s *Connections) NetworkSettings(ctx context.Context) (model.NetworkSettings, error) {
	var result model.NetworkSettings
	var proxies, overrides, roleRouting, userRouting, incoming, limits []byte
	err := s.pool.QueryRow(ctx, `SELECT revision,default_route,proxies,overrides,role_routing,user_routing,incoming,public_limits FROM aiosources.network_settings WHERE singleton`).Scan(&result.Revision, &result.Default, &proxies, &overrides, &roleRouting, &userRouting, &incoming, &limits)
	if err != nil {
		return result, postgres.Wrap("read network settings", err)
	}
	if json.Unmarshal(proxies, &result.Proxies) != nil || json.Unmarshal(overrides, &result.Overrides) != nil || json.Unmarshal(roleRouting, &result.RoleRouting) != nil || json.Unmarshal(userRouting, &result.UserRouting) != nil || json.Unmarshal(incoming, &result.Incoming) != nil || json.Unmarshal(limits, &result.PublicLimits) != nil || result.Validate() != nil {
		return model.NetworkSettings{}, errors.New("Stored network settings are invalid")
	}
	if result.Overrides == nil {
		result.Overrides = map[string]string{}
	}
	result.RoleRouting = cleanScopedRouting(result.RoleRouting)
	result.UserRouting = cleanScopedRouting(result.UserRouting)
	if result.Incoming != nil && result.Incoming.TrustedProxies == nil {
		result.Incoming.TrustedProxies = []string{}
	}
	return result, nil
}

func (s *Connections) UpdateNetworkSettings(ctx context.Context, input model.NetworkSettings) error {
	if input.Proxies == nil {
		input.Proxies = []model.NetworkProxy{}
	}
	if input.Overrides == nil {
		input.Overrides = map[string]string{}
	}
	input.RoleRouting = cleanScopedRouting(input.RoleRouting)
	input.UserRouting = cleanScopedRouting(input.UserRouting)
	if input.Validate() != nil {
		return model.ErrInvalid
	}
	proxies, err := json.Marshal(input.Proxies)
	if err != nil {
		return model.ErrInvalid
	}
	overrides, err := json.Marshal(input.Overrides)
	if err != nil {
		return model.ErrInvalid
	}
	roleRouting, err := json.Marshal(input.RoleRouting)
	if err != nil {
		return model.ErrInvalid
	}
	userRouting, err := json.Marshal(input.UserRouting)
	if err != nil {
		return model.ErrInvalid
	}
	var incoming []byte
	if input.Incoming != nil {
		value := *input.Incoming
		if value.TrustedProxies == nil {
			value.TrustedProxies = []string{}
		}
		incoming, err = json.Marshal(value)
		if err != nil {
			return model.ErrInvalid
		}
	}
	var limits []byte
	if input.PublicLimits != nil {
		limits, err = json.Marshal(input.PublicLimits)
		if err != nil {
			return model.ErrInvalid
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin network settings update", err)
	}
	defer postgres.Rollback(tx)
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM aiosources.network_settings WHERE singleton FOR UPDATE`).Scan(&revision); err != nil {
		return postgres.Wrap("lock network settings", err)
	}
	if revision != input.Revision {
		return model.ErrConflict
	}
	var references []string
	for _, proxy := range input.Proxies {
		references = append(references, proxy.UsernameRef, proxy.PasswordRef, proxy.APIPasswordRef)
	}
	if err := postgres.LockSecretReferences(ctx, tx, references, model.ErrInvalid, "lock proxy credential"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE aiosources.network_settings SET revision=revision+1,default_route=$1,proxies=$2,overrides=$3,role_routing=$4,user_routing=$5,incoming=COALESCE($6,incoming),public_limits=COALESCE($7,public_limits) WHERE singleton`, input.Default, proxies, overrides, roleRouting, userRouting, incoming, limits); err != nil {
		return postgres.Wrap("update network settings", err)
	}
	if err := auditlog.RecordTx(ctx, tx, "info", "network.settings_changed", "", "", "", nil); err != nil {
		return err
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return postgres.Wrap("notify network settings update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit network settings update", err)
	}
	s.networkCache.Invalidate()
	return nil
}
