package debrid

import (
	"context"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

type availabilityObserverKey struct{}

func WithAvailabilityObserver(ctx context.Context, observer func(model.AIOAvailability)) context.Context {
	if observer == nil {
		return ctx
	}
	return context.WithValue(ctx, availabilityObserverKey{}, observer)
}

func EmitAvailability(ctx context.Context, item model.AIOAvailability) {
	if observer, ok := ctx.Value(availabilityObserverKey{}).(func(model.AIOAvailability)); ok && observer != nil {
		observer(item)
	}
}

func validProviderFiles(files []model.AIOFile) bool {
	if len(files) > 10000 {
		return false
	}
	paths := make(map[string]bool, len(files))
	for _, file := range files {
		if file.Path == "" || len(file.Path) > 4096 || strings.ContainsAny(file.Path, "\x00\r\n") || file.Size < 0 || paths[file.Path] {
			return false
		}
		paths[file.Path] = true
	}
	return true
}

func (p *Client) Check(ctx context.Context, service, key string, hashes []string) ([]model.AIOAvailability, error) {
	switch service {
	case "torbox":
		return p.TBCheck(ctx, key, hashes)
	case "premiumize":
		return p.PMCheck(ctx, key, hashes)
	case "realdebrid":
		return p.RDCheck(ctx, key, hashes)
	case "debridlink":
		return p.DLCheck(ctx, key, hashes)
	case "deepbrid":
		return []model.AIOAvailability{}, nil
	default:
		return nil, model.ErrInvalid
	}
}
