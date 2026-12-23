package store

import (
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

// Keep repository types available to callers outside the store boundary.
type (
	BookChangesState   = metadata.BookChangesState
	BookChangeJob      = metadata.BookChangeJob
	SoftwareCursors    = metadata.SoftwareCursors
	SoftwareWarnings   = metadata.SoftwareWarnings
	StoredSoftwareIcon = metadata.StoredSoftwareIcon

	CatalogPageRequest     = sharing.CatalogPageRequest
	ScheduleClock          = runs.ScheduleClock
	RemoteState            = runs.RemoteState
	AIOMetadataPublication = metadata.AIOMetadataPublication
	AIOJob                 = metadata.AIOJob
	CatalogTorrentPolicy   = catalog.CatalogTorrentPolicy
	CatalogRecord          = catalog.CatalogRecord
)

var (
	ErrCatalogAuthentication = sharing.ErrCatalogAuthentication
	ErrCatalogSelection      = sharing.ErrCatalogSelection
	ErrCatalogCursor         = sharing.ErrCatalogCursor
	ErrCatalogExpired        = sharing.ErrCatalogExpired
	ErrCatalogPreparing      = sharing.ErrCatalogPreparing
)

func ValidateShare(input model.ShareInput) error { return sharing.ValidateShare(input) }

func CatalogFields() []string { return sharing.CatalogFields() }

func ValidOccurrenceID(id string) bool { return catalog.ValidOccurrenceID(id) }

func NormalizeSearchFilters(input model.SearchFilters) (model.SearchFilters, error) {
	return catalog.NormalizeSearchFilters(input)
}

func DefaultAIOConfig() model.AIOConfig { return settings.DefaultAIOConfig() }
