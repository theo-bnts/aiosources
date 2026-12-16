package aiosource

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

// ErrArchiveTooManyFiles indicates a multi-file release exceeds the server-side
// streaming archive file limit and should be downloaded file by file instead.
var ErrArchiveTooManyFiles = errors.New("too many files to bundle into a single archive")

// ErrNoMatchingFile indicates a torrent does not contain an unambiguous matching video.
var ErrNoMatchingFile = errors.New("no unambiguous matching video")

type bookFileChoice struct{ Files []model.AIOFile }

var auxiliaryBookFile = regexp.MustCompile(`(?i)^(?:read[ ._-]?me(?:[ ._-]?first)?|read[ ._-]?first|licen[cs]e|changelog|release[ ._-]?notes|file[ ._-]?list|info|cover|sample|preview|extrait)$`)

func isMultiFileResourceType(mediaType string) bool {
	return mediaType == "book" || mediaType == "torrent" || mediaType == "game" || mediaType == "software" || mediaType == "music"
}

func (e *bookFileChoice) Error() string { return "choose a file" }
func (e *bookFileChoice) Unwrap() error { return ErrPending }
func fileSelectionError(files []model.AIOFile, r Resource) error {
	if isMultiFileResourceType(r.Type) && r.File == "" {
		valid := resourceDownloadFiles(files, r)
		if len(valid) > 1 {
			return &bookFileChoice{Files: valid}
		}
	}
	if !isMultiFileResourceType(r.Type) {
		return ErrNoMatchingFile
	}
	return newProviderError("not_found", "")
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

func selectArchiveEntries(files []model.AIOFile, r Resource, needsUnlock bool) ([]model.CatalogArchiveEntry, int64, error) {
	valid := resourceDownloadFiles(files, r)
	if len(valid) == 0 {
		return nil, 0, newProviderError("not_found", "")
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
			return nil, 0, ErrInvalidResponse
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

func archiveFilename(title string) string {
	name := strings.TrimSpace(title)
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "")
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		default:
			return r
		}
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ".")
	if name == "" || name == "." {
		name = "download"
	}
	if strings.HasSuffix(strings.ToLower(name), ".zip") {
		name = strings.TrimRight(strings.TrimSpace(name[:len(name)-4]), ".")
		if name == "" || name == "." {
			name = "download"
		}
	}
	const maxStemBytes = 200
	if len(name) > maxStemBytes {
		cut := maxStemBytes
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = strings.TrimRight(strings.TrimSpace(name[:cut]), ".")
		if name == "" || name == "." {
			name = "download"
		}
	}
	return name + ".zip"
}

func resourceDownloadFiles(files []model.AIOFile, r Resource) []model.AIOFile {
	if r.Type == "music" {
		return musicFiles(files)
	}
	if r.Type != "torrent" && r.Type != "game" && r.Type != "software" {
		return bookFiles(files)
	}
	result := []model.AIOFile{}
	for _, file := range files {
		path := strings.ReplaceAll(file.Path, `\`, "/")
		if file.Path != "" && len(file.Path) <= 4096 && file.Size >= 0 && !sampleRE.MatchString(path) && !auxiliaryBookFile.MatchString(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))) {
			result = append(result, file)
		}
		if len(result) >= 10000 {
			break
		}
	}
	return result
}

func selectDownloadFile(files []model.AIOFile, r Resource) (model.AIOFile, bool) {
	valid := resourceDownloadFiles(files, r)
	if r.File != "" {
		var selected model.AIOFile
		count := 0
		for _, file := range valid {
			if file.Path == r.File {
				selected = file
				count++
			}
		}
		return selected, count == 1
	}
	if len(valid) == 1 {
		return valid[0], true
	}
	return model.AIOFile{}, false
}

func bookFiles(files []model.AIOFile) []model.AIOFile {
	out := []model.AIOFile{}
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.Path))
		if auxiliaryBookFile.MatchString(strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))) {
			continue
		}
		if slices.Contains([]string{".epub", ".pdf", ".mobi", ".azw", ".azw3", ".fb2", ".djvu", ".cbz", ".cbr", ".cb7", ".cba", ".cbt", ".txt", ".rtf", ".doc", ".docx", ".odt", ".lit", ".prc", ".zip", ".rar", ".7z", ".aax", ".aaxc", ".m4b", ".mp3", ".flac", ".m4a", ".ogg", ".opus", ".aac", ".wav"}, ext) && !sampleRE.MatchString(f.Path) && len(f.Path) <= 4096 && len(out) < 10000 {
			out = append(out, f)
		}
	}
	return out
}
func musicFiles(files []model.AIOFile) []model.AIOFile {
	out := []model.AIOFile{}
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.Path))
		if auxiliaryBookFile.MatchString(strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))) {
			continue
		}
		if slices.Contains([]string{".flac", ".mp3", ".m4a", ".alac", ".aac", ".ogg", ".opus", ".wav", ".aif", ".aiff", ".wv", ".dsf", ".dff", ".ape", ".wma", ".zip", ".rar", ".7z"}, ext) && !sampleRE.MatchString(f.Path) && len(f.Path) <= 4096 && len(out) < 10000 {
			out = append(out, f)
		}
	}
	return out
}

func selectBookFile(files []model.AIOFile, path string) (model.AIOFile, bool) {
	valid := bookFiles(files)
	if path != "" {
		for _, f := range valid {
			if f.Path == path {
				return f, true
			}
		}
		return model.AIOFile{}, false
	}
	if len(valid) == 1 {
		return valid[0], true
	}
	return model.AIOFile{}, false
}
