package debrid

import (
	"context"
	"errors"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

type PlaybackError struct {
	Stage string
	Cause error
}

func (e *PlaybackError) Error() string { return "provider playback failed during " + e.Stage }

func (e *PlaybackError) Unwrap() error { return e.Cause }

// playbackFailure records the step that failed. All of them concern the chosen
// torrent, except reading the account inventory.
func playbackFailure(stage string, err error) error {
	if stage != "inventory" {
		err = ItemFailure(err)
	}
	return &PlaybackError{Stage: stage, Cause: err}
}

type Playback struct {
	URL            string
	Files          []model.AIOFile
	ArchiveEntries []model.CatalogArchiveEntry
	ArchiveSize    int64
}

type Archive struct {
	Entries   []model.CatalogArchiveEntry
	FileCount int
	TotalSize int64
	Native    bool
}

var ErrUnsupportedPreparation = errors.New("unsupported provider preparation")

// Prepare resumes a known transfer or records its identifier before continuing.
// known is the file list already read for that transfer, when there is one.
func (p *Client) Prepare(ctx context.Context, service, key, hash, magnet string, r release.Resource, cachedOnly bool, id string, known []model.AIOFile, saveID func(string) error) (Playback, error) {
	switch service {
	case "realdebrid":
		return p.rdPrepare(ctx, key, hash, magnet, r, cachedOnly && id == "", id, saveID)
	case "premiumize":
		return p.pmPrepare(ctx, key, hash, magnet, r, cachedOnly, id, saveID)
	case "debridlink":
		return p.dlPrepare(ctx, key, hash, magnet, r, cachedOnly, id, saveID)
	case "deepbrid":
		return p.dbPrepare(ctx, key, magnet, r, cachedOnly, id, known, saveID)
	default:
		return Playback{}, ErrUnsupportedPreparation
	}
}
