package music

import (
	"regexp"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	musicCodec = `(?:FLAC|ALAC|WAV|AIFF|LOSSLESS|MP3|M4A|AAC|OGG|SACD|DS[DT][ ._-]?(?:64|128|256)|MQA)`
	musicRate  = `(?:(?:16|24|32)[ ._-]?b(?:its?)?|(?:\d{2,3}(?:[., ]\d)?[ ._-]?k|\d{5,6}[ ._-]?)hz|(?:64|96|128|160|192|256|320)[ ._@-]?k(?:b(?:it)?(?:ps|/s|s)?)?|(?:16|24)[-/](?:44|48|88|96|176|192)(?:[., ]\d)?)`
	musicMedia = `(?:web|vinyl|(?:\d+ ?)?(?:cds?|lps?|discs?|disques?))`
	// Words of an edition. They never tell two albums of an artist apart.
	musicEdition = `(?:(?:super|limited|special|tour|japan(?:ese)?|expanded|de-?luxe|collector'?s?|bonus|extended|international|digital|\d+(?:th|st|nd|rd|e|eme|ème)|anniversary|anniversaire|remaster(?:ed|is[eé]e?)?|re-?issue|explicit|edition|[ée]dition|ed|tracks?|full|album|proper|repack|retail|hi-?res|cd-?rip|web-?rip|web-?dl|ep|single|(?:original )?(?:motion picture |game )?(?:soundtrack|score)|ost|bof|booklet|livret|` + musicMedia + `)\b)`
	// "-(EX123)-WEB-2019-Label" ends a name that has no codec.
	musicGluedTail = `-(?:\([^()]*\d[^()]*\)-)?(?:WEB|\d?CD[RSM]?|VINYL|LP|PROMO)-(?:19|20)\d{2}-[\p{L}\p{N}]+`
	VariousArtists = "Various Artists"
)

var (
	// The first technical word ends the name of a release.
	musicFormatRE   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:` + musicMedia + `[ ._-]*)?(?:` + musicCodec + `|` + musicRate + `|(?:CD|VINYL|LP)[ ._-]?RIP|WEB[ ._-]?(?:DL|RIP)|HI[ ._-]?RES|QOBUZ|CDDA)(?:[^\p{L}]|$)|\[320\]|` + musicVariableRate + `|` + musicGluedTail + `$`)
	musicTechRE     = regexp.MustCompile(`(?i)^(?:[^\p{L}\p{N}]*(?:` + musicCodec + `|` + musicRate + `|` + musicMedia + `|(?:19|20)\d{2}|HI[ ._-]?RES|QOBUZ|TIDAL|(?:CD|VINYL|LP|WEB)[ ._-]?(?:RIP|DL)|ISO|\d+(?:[ .]\d)?[ ._-]?mhz|320|proper|` + musicGluedTail + `))*[^\p{L}\p{N}]*(?:- ?[\p{L}\p{N}]+[^\p{L}\p{N}]*)?$`)
	musicTagsRE     = regexp.MustCompile(`^(?:\s*\[[^\]]*\][\s-]*)+`)
	musicSplitRE    = regexp.MustCompile(`\s*[–—|]\s+|\s+[–—|]\s*|\s+-+\s*|\s*-+\s+`)
	musicVariousRE  = regexp.MustCompile(`(?i)^(?:va|v\.a\.?|v/a|various(?: artists?)?|(?:artistes )?divers)(?:[^\p{L}\p{N}]+|$)`)
	musicNoteRE     = regexp.MustCompile(`[ .,;-]*[\[({]([^\[\](){}]*)[\])}]?$`)
	musicLabelRE    = regexp.MustCompile(`(?i)(?:^|[ .,;-]+)` + musicEdition + `$`)
	musicEndYearRE  = regexp.MustCompile(`(?:^|[ .,;-]+)(?:19|20)\d{2}$`)
	musicLeadYearRE = regexp.MustCompile(`^[\[({]?(?:19|20)\d{2}[\])}]?[.,-]? +([\p{L}\p{N}])`)
	// A note describes a release when it names an edition or dates it. Notes
	// about another recording belong to the title.
	musicEditionRE   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])` + musicEdition)
	musicDateRE      = regexp.MustCompile(`^(?:(?:19|20)\d{2}(?:[^\p{L}\p{N}].*)?|(?:[^\s]+ ){0,2}(?:[^\s]*[^\s\d])?(?:19|20)\d{2})$`)
	musicRecordingRE = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:live|concert|en public|(?:re)?mix(?:es|ed|ée?s?)?|mixtape|vol(?:ume)?|pt|parts?|partie|tome|sessions?|demos?|acousti(?:c|que)|instrumentals?|karaok[eé]|unplugged|outtakes|b-sides|raret(?:ies|[eé]s))(?:[^\p{L}]|$)`)
	musicTypeRE      = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(ep|single)(?:[^\p{L}\p{N}]|$)`)
)

// readName lists the possible artists and albums, the most complete names first.
// Albums also contain years and edition words, so only the catalog can tell
// where a title ends.
func (r *Release) readName(raw, album string) {
	s := strings.ReplaceAll(raw, "_", " ")
	if !strings.Contains(strings.TrimSpace(s), " ") {
		s = strings.ReplaceAll(s, ".", " ")
	}
	if tags := musicTagsRE.FindString(s); len(tags) < len(s) {
		s = s[len(tags):]
	}
	name, tail := s, ""
	for _, at := range musicFormatRE.FindAllStringIndex(s, -1) {
		if strings.Trim(s[:at[0]], " []()-") != "" {
			name, tail = s[:at[0]], s[at[0]:]
			break
		}
	}
	for _, match := range musicYearRE.FindAllString(strings.ReplaceAll(raw, "_", " "), -1) {
		if year := parseYear(strings.Trim(match, "()[]")); year > 0 && !slices.Contains(r.Years, year) {
			r.Years = append(r.Years, year)
		}
	}
	if at := strings.LastIndexAny(name, "[({"); at > 0 && !strings.ContainsAny(name[at:], "])}") && !musicRecordingRE.MatchString(name[at:]) {
		// The technical word belongs to a note.
		name = name[:at]
	}
	name = trimName(name)
	primary := -1
	for title := name; title != ""; {
		if declared := musicTypeRE.FindStringSubmatch(title[len(shorterName(title)):]); declared != nil {
			r.Type = strings.ToLower(declared[1])
		}
		known := len(r.Readings)
		if r.read(title, album); len(r.Readings) > known {
			primary = known
		}
		shorter := shorterName(title)
		if shorter == title {
			break
		}
		title = shorter
	}
	if len(r.Readings) == 0 && len(r.Years) == 1 && musicTechRE.MatchString(tail) {
		for title := name; ; title = shorterName(title) {
			if !musicEndYearRE.MatchString(title) {
				r.Joined = append(r.Joined, Normalize(title))
			}
			if shorterName(title) == title {
				break
			}
		}
	}
	if primary < 0 {
		r.Title = name
		return
	}
	// The year and the edition describe the release rather than the album.
	r.Title = trimName(musicLeadYearRE.ReplaceAllString(r.Readings[primary].Title, "$1"))
	if r.Artist == "" {
		r.Artist = r.Readings[primary].Artist
	}
}

// read splits one name at its separators.
func (r *Release) read(name, album string) {
	add := func(artist, title string) {
		artist, title = trimName(artist), trimName(title)
		if musicVariousRE.MatchString(artist) && trimName(musicVariousRE.ReplaceAllString(artist, "")) == "" {
			artist = VariousArtists
		}
		// "Artist (UK) - 1995 Album"
		for _, reading := range []Reading{{artist, title}, {trimName(musicNoteRE.ReplaceAllString(artist, "")), trimName(musicLeadYearRE.ReplaceAllString(title, "$1"))}} {
			if reading.Artist != "" && reading.Title != "" && !slices.Contains(r.Readings, reading) {
				r.Readings = append(r.Readings, reading)
			}
		}
	}
	parts := slices.DeleteFunc(musicSplitRE.Split(name, -1), func(part string) bool { return trimName(part) == "" })
	if len(parts) > 2 {
		// "Artist - 1995 - Album", "Artist - Album - EP"
		parts = slices.DeleteFunc(parts, func(part string) bool { return shorterName(trimName(part)) == "" })
	}
	if album != "" {
		if r.Artist != "" {
			add(r.Artist, album)
		} else if len(parts) > 1 {
			add(parts[0], album)
		}
		return
	}
	if r.Artist != "" {
		if len(parts) > 1 {
			add(r.Artist, strings.Join(parts[1:], " - "))
		}
		add(r.Artist, name)
		return
	}
	if len(parts) > 1 {
		for i := 1; i < len(parts); i++ {
			add(strings.Join(parts[:i], " - "), strings.Join(parts[i:], " - "))
		}
		if len(parts) > 2 {
			// "Genre - Artist - Album"
			add(parts[1], strings.Join(parts[2:], " - "))
		}
		// "Album - Artist"
		add(parts[len(parts)-1], strings.Join(parts[:len(parts)-1], " - "))
	} else if prefix := musicVariousRE.FindString(name); prefix != "" {
		add(VariousArtists, name[len(prefix):])
	}
}

// shorterName removes the last note, label or year of a name.
func shorterName(name string) string {
	if at := musicNoteRE.FindStringSubmatchIndex(name); at != nil {
		note := strings.TrimSpace(name[at[2]:at[3]])
		// "{EX-123}" is the catalog number of the release.
		catalogNumber := name[at[2]-1] == '{' && strings.ContainsAny(note, "0123456789")
		if (catalogNumber || musicEditionRE.MatchString(note) || musicDateRE.MatchString(note)) && !musicRecordingRE.MatchString(note) {
			return trimName(name[:at[0]])
		}
	}
	for _, label := range []*regexp.Regexp{musicLabelRE, musicEndYearRE} {
		if at := label.FindStringIndex(name); at != nil {
			return trimName(name[:at[0]])
		}
	}
	return name
}

func trimName(s string) string {
	return strings.Trim(strings.Join(strings.Fields(s), " "), " -–—.|/,;:\"([{")
}

// IsCreditedTo reports whether an album belongs to an artist under any name.
func IsCreditedTo(info model.MusicInformation, artist string) bool {
	signature := ArtistSignature(artist)
	return signature != "" && slices.ContainsFunc(slices.Concat([]string{info.ArtistCredit}, info.Artists, info.ArtistAliases), func(name string) bool {
		return ArtistSignature(name) == signature || model.SameTitle(name, artist)
	})
}

// SameAlbum reports whether two works are one album that MusicBrainz holds twice.
func SameAlbum(a, b model.AIOWork) bool {
	return a.Music.ArtistCredit == b.Music.ArtistCredit && model.SameTitle(a.DisplayTitle, b.DisplayTitle) &&
		a.Music.PrimaryType == b.Music.PrimaryType && slices.Equal(a.Music.SecondaryTypes, b.Music.SecondaryTypes) && slices.Equal(a.Years, b.Years) &&
		slices.ContainsFunc(a.Music.TrackCounts, func(count int) bool { return slices.Contains(b.Music.TrackCounts, count) })
}
