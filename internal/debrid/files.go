package debrid

import (
	"errors"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

// ErrArchiveTooManyFiles indicates a multi-file release exceeds the server-side
// streaming archive file limit and should be downloaded file by file instead.
var ErrArchiveTooManyFiles = errors.New("too many files to bundle into a single archive")

// ErrNoMatchingFile indicates a torrent does not contain an unambiguous matching video.
var ErrNoMatchingFile = errors.New("no unambiguous matching video")

type FileChoice struct{ Files []model.AIOFile }

func IsMultiFileResource(mediaType string) bool {
	return mediaType == "book" || mediaType == "torrent" || mediaType == "game" || mediaType == "software" || mediaType == "music"
}

func (e *FileChoice) Error() string { return "choose a file" }

func (e *FileChoice) Unwrap() error { return ErrPending }

func FileSelectionError(files []model.AIOFile, r release.Resource) error {
	if IsMultiFileResource(r.Type) && r.File == "" {
		valid := release.DownloadFiles(files, r)
		if len(valid) > 1 {
			return &FileChoice{Files: valid}
		}
	}
	if !IsMultiFileResource(r.Type) {
		return ErrNoMatchingFile
	}
	return NewError("not_found", "")
}

func sumFileSizes(files []model.AIOFile) int64 {
	var total int64
	for _, f := range files {
		if f.Size > 0 {
			total += f.Size
		}
	}
	return total
}

func SelectArchiveEntries(files []model.AIOFile, r release.Resource, needsUnlock bool) ([]model.CatalogArchiveEntry, int64, error) {
	valid := release.DownloadFiles(files, r)
	if len(valid) == 0 {
		return nil, 0, NewError("not_found", "")
	}
	if len(valid) > model.MaxCatalogArchiveFiles {
		return nil, 0, ErrArchiveTooManyFiles
	}
	entries := make([]model.CatalogArchiveEntry, 0, len(valid))
	var total int64
	for _, f := range valid {
		link := f.Link
		if link != "" {
			var err error
			link, err = HTTPSLink(link)
			if err != nil {
				return nil, 0, err
			}
		} else if f.Size > 0 {
			return nil, 0, outbound.ErrInvalidResponse
		}
		if f.Size > 0 {
			total += f.Size
		}
		entries = append(entries, model.CatalogArchiveEntry{
			Path:        f.Path,
			Size:        f.Size,
			Link:        link,
			NeedsUnlock: needsUnlock && link != "",
		})
	}
	return entries, total, nil
}

// selectProviderFile never chooses silently between two files of the same name,
// which some services return for a pack with one folder per season.
func selectProviderFile(files []model.AIOFile, r release.Resource) (model.AIOFile, error) {
	file, ok := release.SelectFile(files, r)
	if !ok {
		return file, FileSelectionError(files, r)
	}
	same := 0
	for _, other := range files {
		if other.Path == file.Path {
			same++
		}
	}
	if same > 1 {
		return file, ErrNoMatchingFile
	}
	return file, nil
}

// Direct-link providers can return a single ready URL or a bundle without
// a separate unlock step. Each provider validates its inventory first.
func selectDirectPlayback(files []model.AIOFile, r release.Resource) (Playback, error) {
	var result Playback
	if r.AllFiles && IsMultiFileResource(r.Type) {
		entries, total, err := SelectArchiveEntries(files, r, false)
		if err != nil {
			return result, err
		}
		if len(entries) > 1 {
			result.ArchiveEntries, result.ArchiveSize, result.Files = entries, total, files
			return result, nil
		}
		if entries[0].Link == "" {
			return result, outbound.ErrInvalidResponse
		}
		result.URL, result.Files = entries[0].Link, files
		return result, nil
	}
	file, err := selectProviderFile(files, r)
	if err != nil {
		return result, err
	}
	result.URL, result.Files = file.Link, files
	return result, nil
}
