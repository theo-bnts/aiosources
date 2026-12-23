// Package games parses game titles, formats and platform hints.
package games

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

type Release struct {
	Title, Normalized string
	// Longer keeps trailing labels that may belong to the title, the most
	// complete reading first: "Example Party Wii", "PC Example Simulator".
	Longer         []string
	Platforms      []string
	Year           *int
	Game, Conflict bool
}

var gameStoreRE = regexp.MustCompile(`(?i)(?:\s*-\s*[\[(]?|[\[(])GOG\b.*$`)

// Remove the generic no-tag marker only after independent game evidence is present.
var gameNoTagRE = regexp.MustCompile(`(?i)(?:\s*-\s*[\[(]?|[\[(])No ?tag\b.*$`)

// A title ends at the first of these labels, wherever it is.
var gameVersionRE = regexp.MustCompile(`(?i)\b(?:v[ ._-]?\d+(?:[ ._-]\d+)+|v[ ._-]?\d{4,}|build[ ._-]?\d+)\w*`)
var gameBareVersionRE = regexp.MustCompile(`([^\sVv]|\S[Vv])\s(\d+(?:\.\d+){2,})`)
var gameExtraRE = regexp.MustCompile(`(?i)[\[(+]|\binc(?:l|l?dlcs?|luding)\b`)

// These labels only end a title when nothing but labels follows them.
var gameLabelRE = regexp.MustCompile(`(?i)[ ,:/-]+(?:(?-i:v ?\d{1,3})|repack|proper|eshop|portable|multi ?\d*|vf|vostfr|fr|en|french|english|german|spanish|italian|russian|japanese|digital download|DRM[ -]?FREE|x86[ -]64|x64|x86|preinstalled|eur?|usa?|jap|jpn|pal|ntsc|vr|pcvr|nsp|nsz|xci|xcz|nup|cci|cia|pkg|iso|rom|wbfs|rvz|dvd|[A-Z]{4}[ -]?\d{5}|` + gamePlatforms + `)$`)

// A file that only completes a game is not that game.
var gameAddonRE = regexp.MustCompile(`(?i)\b(?:updates?|patch|hotfix|fix|dlcs?|add[ -]?ons?|expansion|season pass|soundtrack|ost|trainer|cheats?|mods?|saves?|demo|edition|remaster(?:ed)?|remake|unlocker|collection)\b`)
var gameNoteRE = regexp.MustCompile(`[\[(][^\])]*[\])]`)
var gamePatchRE = regexp.MustCompile(`(?i)^(?:updates?|patch|hotfix|fix)\b([ -]*(?:v ?|#)?\d)?`)
var gameIncludedRE = regexp.MustCompile(`(?i)[+&]|\b(?:inc|incl\w*|with|avec|all|tous|toutes|\d+ dlcs?)\b`)
var gamePlatformRE = regexp.MustCompile(`(?i)\b(?:` + gamePlatforms + `)\b`)

const gamePlatforms = `Windows|Win32|Win64|Win[ ._-]+(?:x86[ ._-]64|x64|x86|32|64)|Linux|macOS|OSX|PC|` + ConsolePlatforms

// ConsolePlatforms is a regular expression that PostgreSQL also reads.
const ConsolePlatforms = `PS[1-5]|PSP|PS[ ._-]?Vita|PlayStation[ ._-]?(?:[1-5]|Portable|Vita)|Nintendo[ ._-]?(?:Switch(?:[ ._-]?2)?|3DS|DS)|Switch(?:[ ._-]?2)?|N3DS|NDS|3DS|Wii ?U|Wii|XBOX[ ._-]?(?:360|ONE|SERIES[ ._-]?[XS])|NSW`

var gameArchitectureRE = regexp.MustCompile(`(?i)\b(?:x64|x86|win(?:32|64))\b`)
var gameImageRE = regexp.MustCompile(`(?i)\s+(?:PS[12] CHD|PSP CSO|Wii (?:RVZ|WBFS)|Wii ?U WUX)$`)
var gameWindowsTagRE = regexp.MustCompile(`(?i)\[WIN +(MULTI\d*|PORTABLE)\b`)

// Short console names are also words, so only a tag of their own is one.
var gameTaggedPlatformRE = regexp.MustCompile(`(?i)[\[(](DS|GBA|GBC|GB|N64|SNES|NES|NGC|GameCube|Dreamcast|(?:VR )?(?:(?:Meta|Oculus) )?Quest ?[23]?)\b[^\])]*[\])]`)
var gameQuestRE = regexp.MustCompile(`^(?:meta |oculus )?quest ?[23]?$`)
var gameYearRE = regexp.MustCompile(`(?:\((?:19|20|21)[0-9]{2}\)|\[(?:19|20|21)[0-9]{2}\])`)
var gameCollectionRE = regexp.MustCompile(`(?i)\b(?:collection|anthology|mega[ ._-]?pack|games[ ._-]?pack)\b`)

func Platform(value string) string {
	v := model.NormalizeTitle(value)
	switch v {
	case "pc", "windows", "win32", "win64", "win x64", "win x86", "win x86 64", "win 32", "win 64", "pc microsoft windows":
		return "windows"
	case "linux", "steamos":
		return "linux"
	case "mac", "macos", "osx", "mac os x":
		return "mac"
	case "ps1", "playstation", "playstation 1":
		return "ps"
	case "ps2", "playstation 2":
		return "ps2"
	case "ps3", "playstation 3":
		return "ps3"
	case "ps4", "playstation 4":
		return "ps4"
	case "ps5", "playstation 5":
		return "ps5"
	case "psp", "playstation portable":
		return "psp"
	case "ps vita", "psvita", "playstation vita":
		return "vita"
	case "nds", "ds", "nintendo ds":
		return "nds"
	case "gamecube", "nintendo gamecube":
		return "ngc"
	case "dreamcast":
		return "dc"
	case "nintendo 64":
		return "n64"
	case "n3ds", "3ds", "nintendo 3ds":
		return "3ds"
	case "switch", "nintendo switch", "nsw":
		return "switch"
	case "switch2", "switch 2", "nintendo switch2", "nintendo switch 2":
		return "switch-2"
	case "xbox 360", "xbox360":
		return "xbox360"
	case "xbox one", "xboxone":
		return "xboxone"
	case "xbox series x", "xbox series s", "xbox series x s":
		return "series-x-s"
	case "wii":
		return "wii"
	case "wiiu", "wii u":
		return "wiiu"
	}
	if gameQuestRE.MatchString(v) {
		// One package usually runs on every headset of the family.
		return "quest"
	}
	return strings.ReplaceAll(v, " ", "-")
}

// Disc images sometimes repeat the first six letters of a title word as an
// uppercase file code. Only remove that redundant abbreviation
// immediately before a known platform/format pair.
func gameImageTitle(title string) string {
	words := strings.Fields(title)
	if len(words) < 2 {
		return title
	}
	code := words[len(words)-1]
	if len(code) != 6 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return title
	}
	for _, word := range words[:len(words)-1] {
		if len(word) >= len(code) && strings.EqualFold(word[:len(code)], code) {
			return strings.Join(words[:len(words)-1], " ")
		}
	}
	return title
}

func ParseRelease(r model.AIORecord) Release {
	h := r.GameHints
	p := Release{Title: r.Title}
	kind := model.NormalizeTitle(h.Kind)
	p.Game = kind == "game" || kind == "games" || kind == "videogame" || kind == "video game"
	p.Game = p.Game || h.IGDB != ""
	for _, c := range h.Categories {
		if c >= 1000 && c < 2000 || c == 4050 {
			p.Game = true
		}
	}
	for _, name := range h.CategoryNames {
		n := model.NormalizeTitle(name)
		if slices.Contains([]string{"game", "games", "video game", "video games", "pc games", "console", "consoles", "console games", "computer games", "jeux", "jeu", "jeux pc", "jeux consoles"}, n) || strings.Contains(n, "jeu video") || strings.Contains(n, "jeux video") {
			p.Game = true
		}
	}
	for _, platform := range h.Platforms {
		if v := Platform(platform); v != "" && !slices.Contains(p.Platforms, v) {
			p.Platforms = append(p.Platforms, v)
		}
	}
	if !p.Game && (r.VideoType != "" || r.IMDb != "" || r.TMDB != "" || r.TVDB != "") {
		return p
	}
	s := r.Title
	if strings.Contains(s, " ") {
		// Only a name written with spaces keeps the dots of a version.
		s = gameBareVersionRE.ReplaceAllString(s, "$1 v$2")
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, ".", " "), "_", " ")
	s = gameWindowsTagRE.ReplaceAllString(s, "[Windows $1")
	markers := gamePlatformRE.FindAllString(s, -1)
	strongPlatform := false
	for _, marker := range markers {
		v := Platform(marker)
		label := model.NormalizeTitle(marker)
		genericSwitch := label == "switch" || label == "switch 2" || label == "switch2"
		strongPlatform = strongPlatform || v != "windows" && v != "mac" && v != "linux" && !genericSwitch
	}
	declaredOther := kind != "" && kind != "game" && kind != "games" && kind != "videogame" && kind != "video game" ||
		slices.ContainsFunc(h.Categories, func(c int) bool { return c >= 3000 && c < 4000 || c > 4000 && c < 5000 && c != 4050 })
	// A console can be a word of an album or a program. It proves nothing
	// against the source, nor next to an architecture that no console has.
	strongPlatform = strongPlatform && !gameArchitectureRE.MatchString(s)
	if !declaredOther && !model.DeclaresMusic(h.Kind, h.Categories, h.CategoryNames) && (strongPlatform || gameStoreRE.MatchString(s)) && r.VideoType == "" && r.IMDb == "" && r.TMDB == "" && r.TVDB == "" {
		p.Game = true
	}
	if !p.Game {
		return p
	}
	p.Conflict = declaredOther || r.VideoType != "" || r.IMDb != "" || r.TMDB != "" || r.TVDB != "" || r.BookHints.Kind == "book" || r.BookHints.Kind == "ebook" || r.BookHints.Kind == "audiobook"
	for _, tag := range gameTaggedPlatformRE.FindAllStringSubmatch(s, -1) {
		markers = append(markers, strings.TrimPrefix(tag[1], "VR "))
	}
	for _, platform := range markers {
		v := Platform(platform)
		if !slices.Contains(p.Platforms, v) {
			p.Platforms = append(p.Platforms, v)
		}
	}
	if at := gameImageRE.FindStringIndex(s); at != nil && len(p.Platforms) == 1 {
		// Keep words such as "Portable" and all numerals in the actual title.
		p.Title = gameImageTitle(s[:at[0]])
		p.Normalized = model.NormalizeTitle(p.Title)
		return p
	}
	p.split(s)
	p.Normalized = model.NormalizeTitle(p.Title)
	return p
}

var gameLeadingTagRE = regexp.MustCompile(`^(?:\s*(?:\[[^\]]*\]|\([^)]*\))[ -]*)+`)
var gameLeadingPlatformRE = regexp.MustCompile(`(?i)^(?:` + gamePlatforms + `)[ -]+`)

// split separates the title from its labels. Labels are also ordinary words, so
// those next to the title are kept in the longer readings.
func (p *Release) split(s string) {
	if at := gameYearRE.FindStringIndex(s); at != nil && len(strings.TrimSpace(s[:at[0]])) > 1 {
		year, _ := strconv.Atoi(strings.Trim(s[at[0]:at[1]], "()[]"))
		p.Year = &year
	}
	if tag := gameLeadingTagRE.FindString(s); len(tag) < len(s) {
		s = s[len(tag):]
	}
	s = gameNoTagRE.ReplaceAllString(gameStoreRE.ReplaceAllString(s, ""), "")
	version := gameVersionRE.FindStringIndex(s)
	if version == nil {
		version = []int{len(s), len(s)}
	}
	extra := gameExtraRE.FindStringIndex(s)
	if extra == nil {
		extra = []int{len(s), len(s)}
	}
	if version[0] < extra[0] {
		if strings.HasPrefix(s[version[0]:], "V ") {
			// "Example V 1.0.3" is the fifth one or the first version.
			p.keepWhole(s[:version[0]] + "V")
		}
		// "Example v1.2 Second Chapter"
		p.keepWhole(s[:version[0]] + strings.TrimLeft(s[version[1]:extra[0]], " "))
	} else if extra[0] < len(s) && s[extra[0]] == '+' {
		// "Example + Another Example"
		rest := s[extra[1]:version[0]]
		if at := gameExtraRE.FindStringIndex(rest); at != nil {
			rest = rest[:at[0]]
		}
		p.keepWhole(s[:extra[0]] + "+" + rest)
	}
	end := min(version[0], extra[0])
	title, tail := gameTrim(s[:end]), s[end:]
	if end == version[0] {
		tail = s[version[1]:]
	}
	tail = gameNoteRE.ReplaceAllStringFunc(tail, dropPatchNote)
	if addon := gameAddonRE.FindStringIndex(tail); addon != nil && !gameIncludedRE.MatchString(tail[:addon[1]]) {
		p.Title = title + " " + tail[addon[0]:addon[1]]
		return
	}
	title = p.keep(title)
	if at := gameLeadingPlatformRE.FindStringIndex(title); at != nil && at[1] < len(title) {
		p.Longer = append(p.Longer, title)
		title = title[at[1]:]
	}
	p.Title = title
}

// "(Update 1.2)" and "(Day 1 Patch)" describe a complete game, but "(Update)"
// and "(Update only)" do not.
func dropPatchNote(note string) string {
	addon := gameAddonRE.FindStringIndex(note)
	if addon == nil {
		return note
	}
	patch := gamePatchRE.FindStringSubmatchIndex(note[addon[0]:])
	if patch == nil || patch[2] < 0 && gameTrim(note[:addon[0]]) == "" {
		return note
	}
	return ""
}

func gameTrim(title string) string { return strings.Trim(title, " []()-_") }

// keep adds the readings that end with labels and returns the title without any.
func (p *Release) keep(title string) string {
	title = p.keepLabels(title)
	if shorter, ok := model.WithoutPackageLabel(title, gameAddonRE); ok {
		p.Longer = append(p.Longer, title)
		title = p.keepLabels(shorter)
	}
	return title
}

func (p *Release) keepLabels(title string) string {
	title = gameTrim(title)
	for {
		at := gameLabelRE.FindStringIndex(title)
		if at == nil || gameTrim(title[:at[0]]) == "" {
			return title
		}
		p.Longer = append(p.Longer, title)
		title = gameTrim(title[:at[0]])
	}
}

// keepWhole also adds the reading without any label.
func (p *Release) keepWhole(title string) {
	title = p.keep(title)
	p.Longer = append(p.Longer, title)
}

// Reading is one possible title, with the year its game must have.
type Reading struct {
	Title string
	Year  *int
}

var gameTrailingYearRE = regexp.MustCompile(`^(.*\S)\s+((?:19|20)\d{2})$`)

// Readings lists the possible titles, the most complete first.
func (p Release) Readings() []Reading {
	readings := []Reading{}
	for _, title := range append(slices.Clone(p.Longer), p.Title) {
		readings = append(readings, Reading{title, p.Year})
	}
	if match := gameTrailingYearRE.FindStringSubmatch(p.Title); match != nil && p.Year == nil {
		year, _ := strconv.Atoi(match[2])
		readings = append(readings, Reading{match[1], &year})
	}
	return readings
}

func PlatformsInTitle(title string) []string { return gamePlatformRE.FindAllString(title, -1) }

func IsCollection(title string) bool {
	return gameCollectionRE.MatchString(strings.ReplaceAll(title, "_", " "))
}
