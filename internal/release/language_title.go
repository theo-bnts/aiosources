package release

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

const ResolutionPattern = `(?i)\b(?:4320p|2160p|1440p|1080[pi]|720p|576p|480p|360p|4K|8K)\b`

var resolutionRE = regexp.MustCompile(ResolutionPattern)

// LanguageCodes exposes the same bounded, normalized audio evidence used
// by Stremio presentation. Arbitrary native strings are never exported as tags.
func LanguageCodes(record model.AIORecord) []string {
	audio, _ := LanguageEvidence(record)
	codes := make([]string, 0, len(audio))
	for _, item := range audio {
		codes = append(codes, item.Code)
	}
	return codes
}

func Languages(r model.AIORecord) []Language {
	audio, _ := LanguageEvidence(r)
	return audio
}

var (
	inlineTagsRE               = regexp.MustCompile(`(?i)\{Tags:([^}]+)\}`)
	trailingAltTitleRE         = regexp.MustCompile(`\s+\|\s+[^\[\{]+$`)
	trailingReleaseGroupRE     = regexp.MustCompile(`(?i)\b(?:x26[45]|h[ .]?26[45]|hevc|avc|av1|xvid|divx|vc[- .]?1|mpeg[ .-]?[24]|web[- .]?dl|webrip|blu[- .]?ray|bdrip|brrip|dvdrip|hdrip|hdtv|remux|aac(?:[ .]?[1257]\.[01])?|e?ac3(?:[ .]?[1257]\.[01])?|ddp?(?:[ .]?[1257]\.[01])?|dts(?:[- .]?hd)?(?:[- .]?ma)?(?:[ .]?[1257]\.[01])?|dtshdma|truehd|atmos|flac(?:[ .]?[1257]\.[01])?|opus(?:[ .]?[1257]\.[01])?|10bits?|2160p|1080[pi]|720p|576p|480p|[1257]\.1|[12]\.0)(?:\s+-\s+(\[[A-Za-z0-9][A-Za-z0-9._-]{0,28}\])|-(\[[A-Za-z0-9][A-Za-z0-9._-]{0,28}\]|[A-Za-z0-9][A-Za-z0-9_]{0,24}(?:-[A-Za-z0-9_]{1,16}){0,2}(?:\.[A-Za-z0-9_]{1,12}){0,2}))(?:\.(?:mkv|mp4|avi|mov|m4v|ts|m2ts|webm|wmv|flv|mpg|mpeg|iso|vob))?(?:\s+\([^)]{2,120}\))?$`)
	leadingBracketPrefixRE     = regexp.MustCompile(`^\s*\[[^\]]+\]\s*`)
	streamLanguageTokenRE      = regexp.MustCompile(`[\p{L}\p{N}]+`)
	hyphenatedBCP47TitleRE     = regexp.MustCompile(`\b(PT|ES|FR|ZH|EN|DE|IT|NL)-(BR|PT|LA|ES|MX|419|FR|CA|BE|CH|HANS|HANT|CN|TW|HK|US|GB|AT)\b`)
	technicalTwoLetterSkipRE   = regexp.MustCompile(`(?i)\b(?:HE[- .]AAC|DTS[- .]ES\b|DTS[- .]HD[- .]HR\b|HI[- .]Res\b|HI10P?\b|NO[- .](?:TAG|VF|VFF|VFQ|FR|FRENCH|DUB)\b)`)
	presentationCodecBoundary  = regexp.MustCompile(`(?i)\b(?:HEVC|AV1|AVC|[HX][ .]?26[45]|VC[- .]?1|MPEG[ .-]?[24])\b`)
	languageAudioCodecBoundary = regexp.MustCompile(`(?i)\b(?:MP3|AAC(?:[1257]\.[01])?|E?AC3(?:[1257]\.[01])?|DDP(?:[1257]\.[01])?|DTS|FLAC|TrueHD|900p)\b`)
	presentationSourceBoundary = regexp.MustCompile(`(?i)\b(?:WEB[- .]?DL|WEBRip|Blu[- .]?Ray|BDRip|BRRip|DVDRip|HDTV|PDTV|SDTV|XviD|DivX|REMUX|INTEGRALE|INTÉGRALE)\b`)
	languageSourceBoundary     = regexp.MustCompile(`(?i)\b(?:WEB[- .]?DL|WEBRip|Blu[- .]?Ray|BDRip|BRRip|DVDRip|HDRip|DVDScr|TVRip|SATRip|VHSRip|CAMRip|HDTV|PDTV|SDTV|XviD|DivX|REMUX|BDMV|4KLight|HDLight)\b`)
	presentationSeasonBoundary = regexp.MustCompile(`(?i)\b(?:season|saison|staffel|stagione|temporada)[ ._-]*\d{1,3}\b`)
	episodeMarkerRE            = regexp.MustCompile(`(?i)\b(?:S\d{1,3}E\d{1,3}|\d{1,2}x\d{1,3}|OAV|OVA|EP\d{1,3})\b`)
	tokenYearRE                = regexp.MustCompile(`^(?:19\d{2}|20\d{2})$`)
	tokenSeasonRE              = regexp.MustCompile(`(?i)^(?:S\d{1,3}(?:E\d{1,3})?|\d{1,2}x\d{1,3})$`)
)

var subtitleContextWords = map[string]bool{
	"sub": true, "subs": true, "subbed": true, "subtitle": true, "subtitles": true,
	"hardsub": true, "hardsubs": true, "softsub": true, "softsubs": true,
	"napisy": true, "soustitres": true, "untertitel": true,
	"sottotitoli": true, "subtitulos": true, "altyazi": true, "altyazili": true,
}

func isTechnicalMetadataMarker(marker *regexp.Regexp) bool {
	return marker != yearRE && marker != seasonRE && marker != crossRE && marker != presentationSeasonBoundary
}

func PresentationMetadataStart(title string) int {
	offset := 0
	if lead := leadingBracketPrefixRE.FindStringIndex(title); lead != nil && lead[1] < len(title) {
		// Skip leading release-group or episode-prefix brackets (e.g. "[S5.E1] The IT Harbor")
		// so the title itself is never mistaken for post-metadata tags.
		offset = lead[1]
	}
	rest := title[offset:]
	start := len(rest)
	fromTechnical := false
	// Language names and words such as CAM can be part of the actual title.
	// Only unambiguous numbering, resolution, codecs or release sources delimit presentation tags.
	markers := []*regexp.Regexp{
		yearRE, seasonRE, crossRE, presentationSeasonBoundary,
		resolutionRE, presentationCodecBoundary, presentationSourceBoundary,
	}
	for _, marker := range markers {
		if at := marker.FindStringIndex(rest); at != nil && at[0] < start {
			start = at[0]
			fromTechnical = isTechnicalMetadataMarker(marker)
		}
	}
	if fromTechnical && start > 0 {
		// When no year or season precedes the technical tag (e.g. "Lanterns.In.Summer.FRENCH.720p"),
		// walk backward across immediately adjacent ALL-CAPS release language/source tags.
		// Never walk backward before a year so titles like "In.French.2024.1080p" stay untouched.
		tokens := streamLanguageTokenRE.FindAllStringIndex(rest[:start], -1)
		for i := len(tokens) - 1; i >= 0; i-- {
			at := tokens[i]
			// Only walk across simple separators (spaces, dots, underscores, hyphens, brackets).
			between := rest[at[1]:start]
			if strings.Trim(between, " ._-[]()") != "" {
				break
			}
			raw := rest[at[0]:at[1]]
			folded := foldLanguageToken(raw)
			isMixedMulti := folded == "multi" && (strings.ContainsFunc(raw, unicode.IsUpper) && raw != strings.ToUpper(raw[:1])+strings.ToLower(raw[1:]))
			if isAllCapsToken(raw) || isMixedMulti {
				if isBackwardWalkableReleaseToken(folded) {
					start = at[0]
					continue
				}
			}
			break
		}
	}
	return offset + start
}

// languageMetadataStart locates where release language tags begin in a title.
// Unlike presentationMetadataStart, it anchors on technical tags (resolution, codec, source)
// and walks backward across contiguous release/language tokens so episode titles placed
// between S01E02 and 1080p (e.g. "Show S01E02 Welsh Nut Custard 1080p") are never scanned.
func languageMetadataStart(title string) int {
	offset := 0
	if lead := leadingBracketPrefixRE.FindStringIndex(title); lead != nil && lead[1] < len(title) {
		offset = lead[1]
	}
	rest := title[offset:]
	techStart := len(rest)
	techMarkers := []*regexp.Regexp{
		resolutionRE, presentationCodecBoundary, languageAudioCodecBoundary, languageSourceBoundary,
	}
	for _, marker := range techMarkers {
		if at := marker.FindStringIndex(rest); at != nil && at[0] < techStart {
			techStart = at[0]
		}
	}
	if techStart == len(rest) {
		// No technical markers present (e.g. "Movie (2024) FRENCH"): fall back to year/season boundary.
		fallback := len(rest)
		for _, marker := range []*regexp.Regexp{yearRE, seasonRE, crossRE, presentationSeasonBoundary} {
			if at := marker.FindStringIndex(rest); at != nil && at[0] < fallback {
				fallback = at[0]
			}
		}
		return offset + fallback
	}
	if techStart == 0 {
		return offset
	}

	// If a movie release year precedes techStart with no episode marker between the year
	// and techStart, everything from the last year onward is release metadata (never an episode title).
	// Requiring yr[0] > 0 avoids treating titles starting with a year (e.g. "2021 An Amber Orchard") as boundaries.
	if years := yearRE.FindAllStringIndex(rest[:techStart], -1); len(years) > 0 {
		lastYear := years[len(years)-1]
		if lastYear[0] > 0 && !episodeMarkerRE.MatchString(rest[lastYear[1]:techStart]) {
			return offset + lastYear[0]
		}
	}

	start := techStart
	tokens := streamLanguageTokenRE.FindAllStringIndex(rest[:techStart], -1)
	i := len(tokens) - 1
	// Phase 1: Walk backward across unambiguous or ALL-CAPS release/language tags
	// and explicit paired "<Lang/Multi/Dual> <Dub|Sub|Audio>" phrases.
	for i >= 0 {
		at := tokens[i]
		if strings.Trim(rest[at[1]:start], " ._-[]()") != "" {
			break
		}
		raw := rest[at[0]:at[1]]
		folded := foldLanguageToken(raw)
		if isUnconditionalBackwardToken(raw, folded) {
			start = at[0]
			i--
			continue
		}
		if (folded == "dub" || folded == "dubs" || folded == "sub" || folded == "subs" || folded == "audio") && i > 0 {
			prev := tokens[i-1]
			if strings.Trim(rest[prev[1]:at[0]], " ._-/") == "" {
				prevRaw := rest[prev[0]:prev[1]]
				prevFolded := foldLanguageToken(prevRaw)
				if isTitleLanguageOrMultiToken(prevRaw, prevFolded) {
					start = prev[0]
					i -= 2
					continue
				}
			}
		}
		break
	}
	// Phase 2: Tentatively walk across TitleCase/lowercase language or release tags
	// (e.g. "Movie (2026) Tamil HQ HDRip", "QXZ.2022.VOSTFR.Telugu-Hindi.2160p"),
	// committing ONLY if the run is immediately preceded by a year or season marker.
	if i >= 0 {
		tentStart := start
		j := i
		for j >= 0 {
			at := tokens[j]
			if strings.Trim(rest[at[1]:tentStart], " ._-[]()") != "" {
				break
			}
			raw := rest[at[0]:at[1]]
			folded := foldLanguageToken(raw)
			if tokenYearRE.MatchString(raw) || tokenSeasonRE.MatchString(raw) {
				if tentStart < start {
					start = tentStart
				}
				break
			}
			if isBackwardWalkableReleaseToken(folded) && (isAllCapsToken(raw) || !isOnlyTwoLetterCode(folded)) {
				tentStart = at[0]
				j--
				continue
			}
			if folded == "dub" || folded == "dubs" || folded == "sub" || folded == "subs" || folded == "audio" {
				tentStart = at[0]
				j--
				continue
			}
			break
		}
	}
	return offset + start
}

func isOnlyTwoLetterCode(folded string) bool {
	if _, ok := titleUppercaseTwoLetter[folded]; !ok {
		return false
	}
	if _, ok := titleScopedAudio[folded]; ok {
		return false
	}
	if _, ok := titleUnambiguousAudio[folded]; ok {
		return false
	}
	if _, ok := subtitleCompoundTokens[folded]; ok {
		return false
	}
	return true
}

func isUnconditionalBackwardToken(raw, folded string) bool {
	if _, ok := titleUnambiguousAudio[folded]; ok {
		return true
	}
	if _, ok := subtitleCompoundTokens[folded]; ok {
		return true
	}
	switch folded {
	case "multi", "multilingual", "multilang", "multiaudio", "dualaudio", "multilingue",
		"vost", "omu", "omeu", "fansub", "fastsub", "subbed":
		return true
	}
	if isAllCapsToken(raw) && isBackwardWalkableReleaseToken(folded) {
		return true
	}
	return false
}

func isTitleLanguageOrMultiToken(raw, folded string) bool {
	switch folded {
	case "multi", "multilingual", "multilang", "multiaudio", "dual", "dualaudio", "multilingue":
		return true
	}
	if _, ok := titleScopedAudio[folded]; ok {
		return true
	}
	if isAllCapsToken(raw) {
		if _, ok := titleUppercaseTwoLetter[folded]; ok {
			return true
		}
	}
	return false
}

func isBackwardWalkableReleaseToken(folded string) bool {
	switch folded {
	case "multi", "multilingual", "multilang", "multiaudio", "dual", "dualaudio", "multilingue",
		"sd", "hd", "hq", "uhd", "ad", "ld", "cp", "vo", "vos", "ov", "vost", "omu", "omeu", "subbed", "custom", "complete", "integrale", "hdlight", "mhd", "light",
		"repack", "proper", "fastsub", "fansub", "subforced", "forced", "uncensored", "extended", "unrated",
		"remastered", "final", "limited", "internal", "readnfo", "hybrid", "dc", "theatrical", "doc", "oav", "ova",
		"web", "dvd", "dvdr", "dvd5", "dvd9", "bd", "iso", "raw", "opus",
		"imax", "3d", "sbs", "hsbs", "ou", "hou", "tob", "hdr", "hdr10", "hdr10plus", "dv", "sdr", "10bit", "8bit", "10bits", "8bits",
		"cr", "amzn", "nf", "dsnp", "atvp", "hmax", "hulu", "pmtp", "pcok", "adn", "wetv", "tver",
		"zee5", "hidive", "funi", "bili", "viki", "mubi", "crav", "itvx", "bbc", "cbc", "arte",
		"ocs", "tf1", "tf1p", "m6", "m6p", "ftv", "ftvp", "frtv", "cnlp", "stsm", "roku", "stan", "sky", "now", "canal", "mycanal", "cplus", "salto", "batch":
		return true
	}
	if _, ok := titleUnambiguousAudio[folded]; ok {
		return true
	}
	if _, ok := titleScopedAudio[folded]; ok {
		return true
	}
	if _, ok := titleUppercaseTwoLetter[folded]; ok {
		return true
	}
	if _, ok := subtitleCompoundTokens[folded]; ok {
		return true
	}
	return false
}

// NativeLanguageEvidence parses only the record's own title and native fields,
// excluding cross-source propagated languages and TMDB original_language inference
// so correspondence computation never feeds back into itself or conflicts with explicit peer audio.
func NativeLanguageEvidence(r model.AIORecord, extraTitles ...string) ([]Language, []Language) {
	var audio, subs languageSet
	parseTitleLanguages(r.Title, &audio, &subs)
	for _, extra := range extraTitles {
		if extra != "" && extra != r.Title {
			parseTitleLanguages(extra, &audio, &subs)
		}
	}
	for _, value := range r.Languages {
		parseStructuredLanguageValue(value, false, &audio, &subs, nil)
	}
	for _, value := range r.SubtitleLanguages {
		parseStructuredLanguageValue(value, true, &audio, &subs, nil)
	}
	return audio.items, subs.items
}

func LanguageEvidence(r model.AIORecord, extraTitles ...string) ([]Language, []Language) {
	var audio, subs languageSet
	originalVersion := parseTitleLanguages(r.Title, &audio, &subs)
	for _, extra := range extraTitles {
		if extra != "" && extra != r.Title {
			if parseTitleLanguages(extra, &audio, &subs) {
				originalVersion = true
			}
		}
	}
	for _, value := range r.Languages {
		parseStructuredLanguageValue(value, false, &audio, &subs, &originalVersion)
	}
	for _, value := range r.SubtitleLanguages {
		parseStructuredLanguageValue(value, true, &audio, &subs, nil)
	}
	for _, code := range r.PropagatedLanguages {
		if code == "multi" {
			audio.addCode("multi")
		} else if normalized := model.NormalizeLanguage(code); normalized != "" {
			audio.addCode(normalized)
		}
	}
	for _, code := range r.PropagatedSubtitleLanguages {
		if code == "multi" {
			subs.addCode("multi")
		} else if normalized := model.NormalizeLanguage(code); normalized != "" {
			subs.addCode(normalized)
		}
	}
	// When no explicit audio language (native, MULTI/DUAL or cross-source peer) is known,
	// combine explicit Original Version or concrete subtitle-only tags (e.g. VOSTFR,
	// SUBFRENCH, VOSE, OmU, OV, VO, ENGSUB) with TMDB's original_language.
	if len(audio.items) == 0 {
		if orig := NormalizeOriginalLanguage(r.OriginalLanguage); orig != "" {
			if originalVersion || hasConcreteLanguage(subs.items) {
				audio.addCode(orig)
			}
		}
	}
	return audio.items, subs.items
}

type consumedBCP47 struct {
	start, end int
	code       string
}

func parseTitleLanguages(title string, audio, subs *languageSet) bool {
	if title == "" {
		return false
	}
	originalVersion := false
	// 1. Parse explicit inline {Tags:...;A=...;S=...;F=...;} blocks (used by some anime indexers)
	// and remove them so subtitle codes never leak into audio evidence.
	cleaned := title
	if strings.IndexByte(cleaned, '{') >= 0 {
		cleaned = inlineTagsRE.ReplaceAllStringFunc(cleaned, func(match string) string {
			inner := inlineTagsRE.FindStringSubmatch(match)
			if len(inner) == 2 {
				parseInlineTagBlock(inner[1], audio, subs)
			}
			return " "
		})
	}
	// 2. Strip trailing alternative titles separated by " | " (common on anime indexers).
	if strings.Contains(cleaned, " | ") {
		cleaned = trailingAltTitleRE.ReplaceAllString(cleaned, "")
	}
	// 3. Mask known technical compounds containing ISO collisions (HE-AAC, DTS-ES, DTS-HD-HR, HI-Res, NO-VF).
	cleaned = technicalTwoLetterSkipRE.ReplaceAllStringFunc(cleaned, func(m string) string {
		return strings.Repeat(" ", len(m))
	})

	metadataAt := languageMetadataStart(cleaned)

	// Identify trailing "-GROUP" (plus optional appended "(Localized Title)") right after a
	// technical tag so release group names (e.g. -iND.DEMO, -AZE, -RoN, -RO, -DEMO-GR, -Dutch_42)
	// and localized titles appended after the group are not mistaken for audio languages.
	groupStart := len(cleaned)
	if strings.IndexByte(cleaned, '-') >= 0 {
		if m := trailingReleaseGroupRE.FindStringSubmatchIndex(cleaned); m != nil {
			gStart, gEnd := m[2], m[3]
			if gStart < 0 {
				gStart, gEnd = m[4], m[5]
			}
			if gStart >= metadataAt && isTrailingReleaseGroup(cleaned[gStart:gEnd]) {
				groupStart = gStart
			}
		}
	}

	// 4. Identify explicit hyphenated uppercase BCP-47 tags after metadataAt (e.g. [PT-BR], [ES-LA], [ZH-HANS]).
	var bcpTags []consumedBCP47
	if strings.IndexByte(cleaned, '-') >= 0 {
		for _, at := range hyphenatedBCP47TitleRE.FindAllStringIndex(cleaned, -1) {
			if at[0] < metadataAt || at[0] >= groupStart {
				continue
			}
			tag := strings.ToLower(cleaned[at[0]:at[1]])
			code := model.NormalizeLanguage(tag)
			if code == "" {
				if base, _, ok := strings.Cut(tag, "-"); ok {
					code = titleUppercaseTwoLetter[base]
				}
			}
			if code == "" {
				continue
			}
			bcpTags = append(bcpTags, consumedBCP47{start: at[0], end: at[1], code: code})
		}
	}

	// 5. Tokenize and compute prefix/suffix subtitle scopes so lists like
	// "SUB ITA ENG GER SPA FRE" and "(English, Russian/Русский, German/Deutsch Subs)"
	// route all subtitle languages cleanly without stealing preceding audio tracks.
	indices := streamLanguageTokenRE.FindAllStringIndex(cleaned, -1)
	foldedTokens := make([]string, len(indices))
	rawTokens := make([]string, len(indices))
	bcpOfToken := make([]int, len(indices))
	for i, at := range indices {
		rawTokens[i] = cleaned[at[0]:at[1]]
		foldedTokens[i] = foldLanguageToken(rawTokens[i])
		bcpOfToken[i] = -1
		for bi, tag := range bcpTags {
			if at[0] >= tag.start && at[1] <= tag.end {
				bcpOfToken[i] = bi
				break
			}
		}
	}

	subMask := computeSubtitleTokenMask(cleaned, indices, rawTokens, foldedTokens, bcpOfToken, metadataAt, groupStart)

	bcpEmitted := make([]bool, len(bcpTags))
	for i, at := range indices {
		if bi := bcpOfToken[i]; bi >= 0 {
			if !bcpEmitted[bi] {
				bcpEmitted[bi] = true
				if subMask[i] {
					subs.addCode(bcpTags[bi].code)
				} else {
					audio.addCode(bcpTags[bi].code)
				}
			}
			continue
		}
		raw := rawTokens[i]
		tok := foldedTokens[i]

		// Unambiguous release audio tokens are safe anywhere in the title.
		if code, ok := titleUnambiguousAudio[tok]; ok {
			if tok == "multifrench" {
				audio.addCode("multi")
			}
			audio.addCode(code)
			if subCode, alsoSub := subtitleCompoundTokens[tok]; alsoSub {
				subs.addCode(subCode)
			}
			continue
		}
		// Unambiguous compound subtitle tokens (VOSTFR, VOSTA, SUBFRENCH, VOSE, SUBITA, ENGSUB, NAPISY, LEGENDADO, etc.).
		if subCode, ok := subtitleCompoundTokens[tok]; ok {
			if tok != "vose" || at[0] >= metadataAt || isAllCapsToken(raw) {
				subs.addCode(subCode)
				if strings.HasPrefix(tok, "vost") || tok == "vose" || tok == "omeu" {
					originalVersion = true
				}
			}
			continue
		}

		if at[0] < metadataAt {
			continue
		}

		// Short hyphenated subtitle markers like "M-SUB" / "M-SUBS" / "E-SUB" / "E-SUBS".
		if (tok == "m" || tok == "e") && i+1 < len(indices) &&
			(foldedTokens[i+1] == "sub" || foldedTokens[i+1] == "subs") &&
			cleaned[at[1]:indices[i+1][0]] == "-" {
			if tok == "m" {
				subs.addCode("multi")
			} else {
				subs.addCode("en")
			}
			continue
		}

		if at[0] >= groupStart {
			continue
		}

		// Explicit Original Version markers inside release metadata (VO, OV, VOS, VOST, OmU, Subbed, Fansub).
		switch tok {
		case "vost", "omu", "omeu", "fansub", "fastsub", "subbed":
			originalVersion = true
			continue
		case "vo", "ov", "vos":
			if isAllCapsToken(raw) && !isFollowedByHyphenDigits(cleaned, at[1]) {
				originalVersion = true
			}
			continue
		}

		subContext := subMask[i]

		// Multi / Dual audio markers (never inside trailing -GROUP or appended localized title).
		if tok == "multi" || tok == "multilingual" || tok == "multilang" || tok == "multiaudio" || tok == "dualaudio" || tok == "multilingue" {
			if subContext {
				subs.addCode("multi")
			} else {
				audio.addCode("multi")
			}
			continue
		}
		if tok == "dual" {
			// Guard against "Dual Layer" / "Dual Disc" media descriptors.
			if i+1 < len(indices) && (foldedTokens[i+1] == "layer" || foldedTokens[i+1] == "disc") {
				continue
			}
			if subContext {
				subs.addCode("multi")
			} else {
				audio.addCode("multi")
			}
			continue
		}

		// Collision-free full language names & unambiguous 3-letter codes.
		if lang, ok := titleScopedAudio[tok]; ok {
			if subContext {
				subs.add(lang)
			} else {
				audio.add(lang)
			}
			continue
		}

		// 2-letter codes in titles MUST be ALL-CAPS, not followed by "-<digits>" (e.g. SR-42, AR-15).
		if isAllCapsToken(raw) && !isFollowedByHyphenDigits(cleaned, at[1]) {
			if code, ok := titleUppercaseTwoLetter[tok]; ok {
				if subContext {
					subs.addCode(code)
				} else {
					audio.addCode(code)
				}
			}
		}
	}
	return originalVersion
}

func isFollowedByHyphenDigits(s string, end int) bool {
	if end+1 >= len(s) || s[end] != '-' {
		return false
	}
	return s[end+1] >= '0' && s[end+1] <= '9'
}

func computeSubtitleTokenMask(cleaned string, indices [][]int, rawTokens, foldedTokens []string, bcpOfToken []int, metadataAt, groupStart int) []bool {
	subMask := make([]bool, len(indices))
	isLangAt := func(idx int) bool {
		if idx < 0 || idx >= len(indices) || indices[idx][0] < metadataAt || indices[idx][0] >= groupStart {
			return false
		}
		if bcpOfToken[idx] >= 0 {
			return true
		}
		tok := foldedTokens[idx]
		if tok == "dual" && idx+1 < len(indices) && (foldedTokens[idx+1] == "layer" || foldedTokens[idx+1] == "disc") {
			return false
		}
		if isAllCapsToken(rawTokens[idx]) && isFollowedByHyphenDigits(cleaned, indices[idx][1]) {
			if _, onlyTwo := titleUppercaseTwoLetter[tok]; onlyTwo {
				if _, scoped := titleScopedAudio[tok]; !scoped {
					return false
				}
			}
		}
		return isTitleLanguageOrMultiToken(rawTokens[idx], tok)
	}
	markBCP := func(idx int) {
		subMask[idx] = true
		if bi := bcpOfToken[idx]; bi >= 0 {
			for j := idx - 1; j >= 0 && bcpOfToken[j] == bi; j-- {
				subMask[j] = true
			}
			for j := idx + 1; j < len(indices) && bcpOfToken[j] == bi; j++ {
				subMask[j] = true
			}
		}
	}

	for k := range indices {
		if indices[k][0] < metadataAt || indices[k][0] >= groupStart {
			continue
		}
		if !subtitleContextWords[foldedTokens[k]] {
			continue
		}

		// Check if tightly bound as a suffix to k-1 via '-' or '_' (e.g. "Eng-Sub", "JPN_SUB", "Multi-Subs").
		tightlyBoundToPrev := false
		if k > 0 && isLangAt(k-1) {
			sepPrev := cleaned[indices[k-1][1]:indices[k][0]]
			if sepPrev == "-" || sepPrev == "_" {
				tightlyBoundToPrev = true
			}
		}

		// Case 1: Prefix keyword ("SUB ITA ENG GER SPA FRE", "Sub. Español", "HARD SUB (ZH-HANS)", "Napisy PL").
		isPrefix := false
		if !tightlyBoundToPrev && k+1 < len(indices) && isLangAt(k+1) {
			sepNext := cleaned[indices[k][1]:indices[k+1][0]]
			if !strings.ContainsAny(sepNext, "])|;") && strings.Trim(sepNext, " ._-([:/+&") == "" {
				isPrefix = true
			}
		}
		if isPrefix {
			for j := k + 1; j < len(indices) && isLangAt(j); j++ {
				if j > k+1 {
					sep := cleaned[indices[j-1][1]:indices[j][0]]
					sameBCP := bcpOfToken[j] >= 0 && bcpOfToken[j] == bcpOfToken[j-1]
					if !sameBCP {
						if strings.ContainsAny(sep, "])|;") || strings.Trim(sep, " ._,/+&") != "" {
							break
						}
					}
				}
				markBCP(j)
			}
			continue
		}

		// Case 2: Suffix keyword ("Eng-Subs", "JPN_SUB", "NL SUBS", "(English, Russian/Русский, German/Deutsch Subs)").
		if k > 0 && isLangAt(k-1) {
			sepPrev := cleaned[indices[k-1][1]:indices[k][0]]
			if strings.Trim(sepPrev, " ._-/:") == "" {
				markBCP(k - 1)
				for j := k - 2; j >= 0 && isLangAt(j); j-- {
					sameBCP := bcpOfToken[j] >= 0 && bcpOfToken[j] == bcpOfToken[j+1]
					if !sameBCP {
						sep := cleaned[indices[j][1]:indices[j+1][0]]
						if !strings.ContainsAny(sep, ",/+&") || strings.Trim(sep, " ,/+&") != "" {
							break
						}
					}
					markBCP(j)
				}
			}
		}
	}
	return subMask
}

func isTrailingReleaseGroup(groupRaw string) bool {
	trimmed := strings.Trim(groupRaw, "[]")
	folded := foldLanguageToken(trimmed)
	// Keep explicit trailing language/subtitle markers such as "-VOSTFR", "-Multisub", "-NLSubs", "-EngDub", "-OmU".
	if strings.Contains(folded, "sub") || strings.Contains(folded, "vost") || strings.Contains(folded, "dub") || folded == "omu" || folded == "omeu" {
		return false
	}
	// Never treat an explicit single-token full language name (>=4 runes) or multi/unambiguous tag (e.g. "-FRENCH", "-ITALIAN", "-MULTI") as a release group.
	// Short 3-letter release group tags like "-SRP" remain treated as release groups.
	if utf8.RuneCountInString(folded) >= 4 {
		if _, ok := titleScopedAudio[folded]; ok {
			return false
		}
	}
	if _, ok := titleUnambiguousAudio[folded]; ok {
		return false
	}
	if _, ok := subtitleCompoundTokens[folded]; ok {
		return false
	}
	if folded == "multi" || folded == "dual" {
		return false
	}
	if strings.ContainsAny(trimmed, ".-") {
		parts := strings.FieldsFunc(trimmed, func(r rune) bool { return r == '.' || r == '-' })
		for _, part := range parts {
			p := foldLanguageToken(part)
			if p == "" {
				continue
			}
			if _, ok := titleScopedAudio[p]; ok {
				return false
			}
			if _, ok := titleUnambiguousAudio[p]; ok {
				return false
			}
			if _, ok := subtitleCompoundTokens[p]; ok {
				return false
			}
			switch p {
			case "multi", "dual", "x264", "x265", "h264", "h265", "hevc", "avc", "av1",
				"aac", "ac3", "eac3", "ddp", "dts", "atmos", "truehd", "flac", "opus",
				"1080p", "720p", "2160p", "480p", "576p", "web", "dl", "webdl", "webrip", "bluray", "remux":
				return false
			}
		}
	}
	return true
}

func parseInlineTagBlock(block string, audio, subs *languageSet) {
	for _, entry := range strings.Split(block, ";") {
		entry = strings.TrimSpace(entry)
		key, values, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		var target *languageSet
		switch key {
		case "A":
			target = audio
		case "S", "F":
			target = subs
		default:
			continue
		}
		for _, item := range strings.Split(values, ",") {
			if lang, ok := lookupStructuredExact(item); ok {
				target.add(lang)
			}
		}
	}
}
