package debrid

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func (p *Client) validateExtendedKey(ctx context.Context, service, key string) error {
	switch service {
	case "realdebrid":
		var user struct {
			Type    string `json:"type"`
			Premium *int64 `json:"premium"`
		}
		if err := p.providerJSON(ctx, service, key, http.MethodGet, "user", nil, &user); err != nil {
			return err
		}
		if user.Type == "" || user.Premium == nil {
			return outbound.ErrInvalidResponse
		}
		if user.Type != "premium" || *user.Premium <= 0 {
			return NewError("subscription", "")
		}
	case "premiumize":
		var user struct {
			PremiumUntil *json.Number `json:"premium_until"`
			Customer     string       `json:"customer_id"`
		}
		if err := p.providerJSON(ctx, service, key, http.MethodGet, "account/info", nil, &user); err != nil {
			return err
		}
		if user.Customer == "" {
			return outbound.ErrInvalidResponse
		}
		if user.PremiumUntil == nil {
			return NewError("subscription", "")
		}
		until, err := user.PremiumUntil.Int64()
		if err != nil {
			return outbound.ErrInvalidResponse
		}
		if until <= time.Now().Unix() {
			return NewError("subscription", "")
		}
	case "debridlink":
		var user struct {
			Type *int   `json:"accountType"`
			Left *int64 `json:"premiumLeft"`
		}
		if err := p.providerJSON(ctx, service, key, http.MethodGet, "account/infos", nil, &user); err != nil {
			return err
		}
		if user.Type == nil || *user.Type < 0 || *user.Type > 2 || user.Left == nil {
			return outbound.ErrInvalidResponse
		}
		if *user.Type == 0 || (*user.Type == 1 && *user.Left <= 0) {
			return NewError("subscription", "")
		}
	case "deepbrid":
		var user struct {
			Type string `json:"type"`
		}
		if err := p.providerJSON(ctx, service, key, http.MethodGet, "user", nil, &user); err != nil {
			return err
		}
		if user.Type == "" {
			return outbound.ErrInvalidResponse
		}
		if user.Type != "premium" {
			return NewError("subscription", "")
		}
	default:
		return model.ErrInvalid
	}
	return nil
}

func (p *Client) ValidateKey(ctx context.Context, service, key string) error {
	path := "user/me?settings=false"
	if service == "alldebrid" {
		path = "v4/user"
	} else if service != "torbox" {
		return p.validateExtendedKey(ctx, service, key)
	}
	data, err := p.request(ctx, service, key, "GET", path, nil, "")
	if err != nil {
		return err
	}
	defer clear(data)
	if service == "alldebrid" {
		var payload struct {
			User *struct {
				Premium bool `json:"isPremium"`
			} `json:"user"`
		}
		if json.Unmarshal(data, &payload) != nil || payload.User == nil {
			return outbound.ErrInvalidResponse
		}
		if !payload.User.Premium {
			return NewError("subscription", "")
		}
	} else {
		var payload struct {
			ID   *json.Number `json:"id"`
			Plan *int         `json:"plan"`
		}
		if json.Unmarshal(data, &payload) != nil || payload.ID == nil {
			return outbound.ErrInvalidResponse
		}
		if id, err := payload.ID.Int64(); err != nil || id < 0 {
			return outbound.ErrInvalidResponse
		}
		// Plan 0 is the free plan, also given to ended subscriptions. It cannot
		// use the API to list or play files.
		if payload.Plan != nil && *payload.Plan == 0 {
			return NewError("subscription", "")
		}
	}
	return nil
}
