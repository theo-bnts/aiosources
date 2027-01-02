package storetest

import (
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

// DefaultAIOConfig returns the configuration of an instance that saved none.
func DefaultAIOConfig() model.AIOConfig { return settings.DefaultAIOConfig() }
