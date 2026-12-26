package software

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

// HomebrewStats summarizes a streamed Homebrew Cask JSON import.
type HomebrewStats struct {
	CasksRead       int64
	EntriesEmitted  int64
	SkippedDisabled int64
	InvalidCasks    int64
}

type homebrewCaskPayload struct {
	Token              string          `json:"token"`
	OldTokens          []string        `json:"old_tokens"`
	Name               []string        `json:"name"`
	Desc               string          `json:"desc"`
	Homepage           string          `json:"homepage"`
	Version            string          `json:"version"`
	Languages          []string        `json:"languages"`
	Disabled           bool            `json:"disabled"`
	SupportedPlatforms json.RawMessage `json:"supported_platforms"`
}

// StreamHomebrewCasks streams the JSON array returned by
// https://formulae.brew.sh/api/cask.json, ignoring disabled=true casks.
func StreamHomebrewCasks(ctx context.Context, r io.Reader, batchSize int, emit func([]SourceEntry) error) (HomebrewStats, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return HomebrewStats{}, fmt.Errorf("read homebrew cask json: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return HomebrewStats{}, errors.New("expected homebrew cask json array")
	}

	var stats HomebrewStats
	batch := make([]SourceEntry, 0, batchSize)

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := emit(batch); err != nil {
			return err
		}
		stats.EntriesEmitted += int64(len(batch))
		batch = batch[:0]
		return nil
	}

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		var cask homebrewCaskPayload
		if err := dec.Decode(&cask); err != nil {
			return stats, fmt.Errorf("decode homebrew cask entry: %w", err)
		}
		stats.CasksRead++
		if cask.Disabled {
			stats.SkippedDisabled++
			continue
		}
		token := HomebrewCask(cask.Token)
		if token == "" {
			stats.InvalidCasks++
			continue
		}
		var primaryName string
		var aliases []string
		for _, n := range cask.Name {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			if primaryName == "" {
				primaryName = n
			} else if !strings.EqualFold(n, primaryName) && !slices.Contains(aliases, n) && len(aliases) < 16 {
				aliases = append(aliases, n)
			}
		}
		if primaryName == "" {
			primaryName = HumanizeCPEToken(strings.ReplaceAll(token, "-", "_"))
		}
		if !strings.EqualFold(token, primaryName) && !slices.Contains(aliases, token) && len(aliases) < 16 {
			aliases = append(aliases, token)
		}
		for _, old := range cask.OldTokens {
			if tok := HomebrewCask(old); tok != "" && !slices.Contains(aliases, tok) && len(aliases) < 16 {
				aliases = append(aliases, tok)
			}
		}
		platforms := parseHomebrewPlatforms(cask.SupportedPlatforms)
		langs := make([]string, 0, len(cask.Languages))
		for _, l := range cask.Languages {
			base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(l)), "-")
			if base != "" && len(base) <= 3 && !slices.Contains(langs, base) && len(langs) < 16 {
				langs = append(langs, base)
			}
		}
		slices.Sort(langs)

		version := strings.TrimSpace(cask.Version)
		if version == "latest" {
			version = ""
		}
		if comma := strings.IndexByte(version, ','); comma > 0 {
			version = strings.TrimSpace(version[:comma])
		}

		batch = append(batch, sanitizeSourceEntry(SourceEntry{
			Source:        "homebrew",
			ExternalID:    token,
			Part:          "a",
			Name:          primaryName,
			ProductNorm:   Normalize(primaryName),
			Description:   model.TruncateUTF8(strings.TrimSpace(cask.Desc), 1000),
			LatestVersion: version,
			HomepageKey:   CanonicalHomepageKey(cask.Homepage),
			Platforms:     platforms,
			Tags:          []string{},
			Languages:     langs,
			Aliases:       aliases,
			IsPlugin:      false,
		}))
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				return stats, err
			}
		}
	}
	if _, err := dec.Token(); err != nil {
		return stats, err
	}
	if err := requireJSONEnd(dec); err != nil {
		return stats, err
	}
	if stats.CasksRead == 0 {
		return stats, errors.New("Homebrew catalog contains no casks")
	}
	if err := flush(); err != nil {
		return stats, err
	}
	return stats, nil
}

func parseHomebrewPlatforms(raw json.RawMessage) []string {
	out := []string{"macos"}
	if len(raw) == 0 || string(raw) == "null" {
		return out
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, item := range list {
			if p := NormalizePlatform(item); p != "" && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		slices.Sort(out)
		return out
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil {
		for key := range obj {
			if p := NormalizePlatform(key); p != "" && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		slices.Sort(out)
		return out
	}
	return out
}
