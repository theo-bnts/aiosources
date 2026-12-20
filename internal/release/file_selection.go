package release

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

var auxiliaryBookFile = regexp.MustCompile(`(?i)^(?:read[ ._-]?me(?:[ ._-]?first)?|read[ ._-]?first|licen[cs]e|changelog|release[ ._-]?notes|file[ ._-]?list|info|cover|sample|preview|extrait)$`)

func DownloadFiles(files []model.AIOFile, r Resource) []model.AIOFile {
	if r.Type == "music" {
		return musicFiles(files)
	}
	if r.Type != "torrent" && r.Type != "game" && r.Type != "software" {
		return BookFiles(files)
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
	valid := DownloadFiles(files, r)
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

func BookFiles(files []model.AIOFile) []model.AIOFile {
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
	valid := BookFiles(files)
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

func IsVideoFile(path string) bool { return videoRE.MatchString(path) && !sampleRE.MatchString(path) }
