package release

import (
	"cmp"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/theo-bnts/aiosources/internal/model"
)

type Language struct {
	Code, flag string
}

type languageSpec struct {
	Code, flag string
	isoCodes   []string // Safe 3-letter ISO / regional codes usable in both structured fields and scoped titles.
	structOnly []string // Structured-only ISO/compact aliases (e.g. collision-prone 3-letter codes like mal, cat, est).
	titleNames []string // Collision-free full names/endonyms usable in scoped titles and structured fields.
}

// Keep all 33 original v1 flags unchanged; extend coverage internationally for
// additional cinema and torrent languages without inventing ambiguous flags.
var streamLanguageCatalog = []languageSpec{
	{"fr", "🇫🇷", []string{"fra", "fre"}, []string{"frfr", "frca", "frbe", "frch"}, []string{"french", "francais", "quebecois"}},
	{"en", "🇬🇧", []string{"eng"}, []string{"enus", "engb", "enau", "enca"}, []string{"english", "anglais", "ingles", "englisch", "inglese", "angielski", "английский", "英語", "영어", "英语"}},
	{"es", "🇪🇸", []string{"spa", "esp"}, []string{"eses", "esla", "esmx", "es419", "lat"}, []string{"spanish", "espanol", "espagnol", "castellano", "latino", "spanisch", "spagnolo", "hiszpanski", "испанский"}},
	{"de", "🇩🇪", []string{"ger", "deu"}, []string{"dede", "deat", "dech"}, []string{"german", "deutsch", "allemand", "aleman", "tedesco", "niemiecki", "немецкий"}},
	{"it", "🇮🇹", []string{"ita"}, []string{"itit"}, []string{"italian", "italiano", "italien", "italienisch", "wloski", "итальянский"}},
	{"pt", "🇵🇹", []string{"por", "pob", "ptbr"}, []string{"ptpt", "pt-br", "pt-pt"}, []string{"portuguese", "portugues", "portugais", "portugiesisch", "portoghese", "brazilian", "brasileiro", "португальский"}},
	{"nl", "🇳🇱", []string{"dut", "nld"}, []string{"nlnl", "nlbe"}, []string{"dutch", "nederlands", "neerlandais", "vlaams", "flemish", "niederlandisch", "holandes"}},
	{"ru", "🇷🇺", []string{"rus"}, []string{"ruru"}, []string{"russian", "russe", "russisch", "rosyjski", "русский"}},
	{"ja", "🇯🇵", []string{"jpn", "jap"}, []string{"jajp", "jp"}, []string{"japanese", "japonais", "japones", "japanisch", "giapponese", "japonski", "японский", "日本語"}},
	{"ko", "🇰🇷", []string{"kor"}, []string{"kokr", "kr"}, []string{"korean", "coreen", "coreano", "koreanisch", "koreanski", "корейский", "한국어"}},
	{"zh", "🇨🇳", []string{"zho", "chi", "cmn", "yue"}, []string{"zhhans", "zhhant", "zhcn", "zhtw", "zhhk", "chs", "cht"}, []string{"chinese", "chinois", "chinesisch", "cinese", "chinski", "mandarin", "cantonese", "cantonais", "китайский", "中文"}},
	{"hi", "🇮🇳", []string{"hin"}, []string{"hiin"}, []string{"hindi", "हिन्दी", "हिंदी"}},
	{"ar", "🇸🇦", []string{"ara"}, []string{"arsa", "areg"}, []string{"arabic", "arabe", "arabisch", "arabski", "арабский", "العربية"}},
	{"pl", "🇵🇱", []string{"pol"}, []string{"plpl"}, []string{"polish", "polonais", "polski", "polnisch", "польский"}},
	{"tr", "🇹🇷", []string{"tur"}, []string{"trtr"}, []string{"turkish", "turkce", "turkisch", "турецкий"}},
	{"sv", "🇸🇪", []string{"swe"}, []string{"svse"}, []string{"swedish", "svenska", "suedois", "schwedisch", "шведский"}},
	{"no", "🇳🇴", []string{"nor"}, []string{"nono", "nob", "nno"}, []string{"norwegian", "norsk", "norvegien", "norwegisch", "норвежский"}},
	{"da", "🇩🇰", []string{"dan"}, []string{"dadk", "dk"}, []string{"danish", "dansk", "danois", "danisch", "датский"}},
	{"fi", "🇫🇮", nil, []string{"fin", "fifi"}, []string{"finnish", "suomi", "finnois", "finnisch", "финский"}},
	{"cs", "🇨🇿", []string{"ces", "cze"}, []string{"cscz", "cz"}, []string{"czech", "cestina", "tcheque", "tschechisch", "чешский"}},
	{"sk", "🇸🇰", []string{"slk", "slo"}, []string{"sksk"}, []string{"slovak", "slovencina", "slovaque", "slowakisch", "словацкий"}},
	{"hu", "🇭🇺", []string{"hun"}, []string{"huhu"}, []string{"hungarian", "magyar", "hongrois", "ungarisch", "венгерский"}},
	{"ro", "🇷🇴", []string{"rum"}, []string{"ron", "roro"}, []string{"romanian", "romana", "roumain", "rumanisch", "румынский"}},
	{"el", "🇬🇷", []string{"ell", "gre"}, []string{"elgr", "gr"}, []string{"greek", "ellinika", "griechisch", "ελληνικα", "ελληνικά", "греческий"}},
	{"he", "🇮🇱", []string{"heb"}, []string{"heil", "iw"}, []string{"hebrew", "ivrit", "hebreu", "hebraisch", "עברית", "иврит"}},
	{"th", "🇹🇭", []string{"tha"}, []string{"thth"}, []string{"thai", "thailandais", "ไทย", "ภาษาไทย", "тайский"}},
	{"vi", "🇻🇳", nil, []string{"vie", "vivn"}, []string{"vietnamese", "vietnamien", "vietnamesisch", "вьетнамский"}},
	{"id", "🇮🇩", nil, []string{"ind", "idid"}, []string{"indonesian", "indonesien", "indonesisch", "индонезийский"}},
	{"uk", "🇺🇦", []string{"ukr"}, []string{"ukua", "ua"}, []string{"ukrainian", "ukrainien", "ukrainisch", "українська", "украинский"}},
	{"bg", "🇧🇬", []string{"bul"}, []string{"bgbg"}, []string{"bulgarian", "bulgare", "bulgarisch", "български", "болгарский"}},
	{"hr", "🇭🇷", []string{"hrv"}, []string{"hrhr"}, []string{"croatian", "hrvatski", "croate", "kroatisch", "хорватский"}},
	{"sr", "🇷🇸", []string{"srp"}, []string{"scc", "srrs", "srlatn", "srcyrl"}, []string{"serbian", "srpski", "serbe", "serbisch", "српски", "сербский"}},
	{"sl", "🇸🇮", nil, []string{"slv", "slsi"}, []string{"slovenian", "slovene", "slovenscina", "slowenisch", "словенский"}},
	// Additional major international languages.
	{"fa", "🇮🇷", nil, []string{"fas", "per", "fair"}, []string{"persian", "farsi", "persan", "persisch", "فارسی"}},
	{"ur", "🇵🇰", []string{"urd"}, []string{"urpk"}, []string{"urdu", "ourdou", "اردو"}},
	{"bn", "🇧🇩", nil, []string{"ben", "bnbd", "bnin"}, []string{"bengali", "bangla", "বাংলা"}},
	{"ta", "🇮🇳", []string{"tam"}, []string{"tain"}, []string{"tamil", "tamoul", "தமிழ்"}},
	{"te", "🇮🇳", []string{"tel"}, []string{"tein"}, []string{"telugu", "తెలుగు"}},
	{"ml", "🇮🇳", nil, []string{"mal", "mlin"}, []string{"malayalam", "മലയാളം"}},
	{"kn", "🇮🇳", nil, []string{"kan", "knin"}, []string{"kannada", "ಕನ್ನಡ"}},
	{"mr", "🇮🇳", nil, []string{"mar", "mrin"}, []string{"marathi", "मराठी"}},
	{"gu", "🇮🇳", []string{"guj"}, []string{"guin"}, []string{"gujarati", "ગુજરાતી"}},
	{"pa", "🇮🇳", nil, []string{"pan", "pain"}, []string{"punjabi", "panjabi", "ਪੰਜਾਬੀ"}},
	{"ms", "🇲🇾", nil, []string{"msa", "may", "msmy"}, []string{"malay", "malais", "melayu"}},
	{"tl", "🇵🇭", nil, []string{"tgl", "fil", "tlph", "filph"}, []string{"tagalog", "filipino"}},
	{"ca", "", nil, []string{"cat", "caes"}, []string{"catalan", "catala"}},
	{"eu", "", nil, []string{"eus", "baq", "eues"}, []string{"basque", "euskera", "euskara"}},
	{"gl", "", nil, []string{"glg", "gles"}, []string{"galician", "galego"}},
	{"is", "🇮🇸", nil, []string{"isl", "ice", "isis"}, []string{"icelandic", "islenska", "islandais", "islandisch"}},
	{"et", "🇪🇪", nil, []string{"est", "etee"}, []string{"estonian", "eesti", "estonien", "estnisch"}},
	{"lv", "🇱🇻", nil, []string{"lav", "lvlv"}, []string{"latvian", "latviesu", "letton", "lettisch"}},
	{"lt", "🇱🇹", nil, []string{"lit", "ltlt"}, []string{"lithuanian", "lietuviu", "lituanien", "litauisch"}},
	{"ka", "🇬🇪", nil, []string{"kat", "geo", "kage"}, []string{"georgian", "georgien", "georgisch", "ქართული"}},
	{"hy", "🇦🇲", nil, []string{"hye", "arm", "hyam"}, []string{"armenian", "armenien", "armenisch", "հայերեն"}},
	{"az", "🇦🇿", nil, []string{"aze", "azaz"}, []string{"azerbaijani", "azeri", "azerbaidjanais"}},
	{"kk", "🇰🇿", nil, []string{"kaz", "kkkz"}, []string{"kazakh", "қазақ"}},
	{"sq", "🇦🇱", nil, []string{"sqi", "alb", "sqal"}, []string{"albanian", "shqip", "albanais", "albanisch"}},
	{"mk", "🇲🇰", nil, []string{"mkd", "mac", "mkmk"}, []string{"macedonian", "macedonien", "mazedonisch", "македонски"}},
	{"bs", "🇧🇦", nil, []string{"bos", "bsba"}, []string{"bosnian", "bosanski", "bosniaque", "bosnisch"}},
	{"ga", "🇮🇪", nil, []string{"gle", "gaie", "irish"}, []string{"gaeilge", "irlandais", "irisch"}},
	{"af", "🇿🇦", nil, []string{"afr", "afza"}, []string{"afrikaans"}},
	{"sw", "🇰🇪", nil, []string{"swa", "swke"}, []string{"swahili", "kiswahili"}},
	{"be", "🇧🇾", nil, []string{"bel", "beby"}, []string{"belarusian", "bielorusse", "беларуская"}},
	{"cy", "", nil, []string{"cym", "wel", "cygb"}, []string{"welsh", "cymraeg", "gallois"}},
	{"mn", "🇲🇳", nil, []string{"mon", "mnmn"}, []string{"mongolian", "монгол"}},
	{"ne", "🇳🇵", nil, []string{"nep", "nenp"}, []string{"nepali", "नेपाली"}},
	{"si", "🇱🇰", nil, []string{"sin", "silk"}, []string{"sinhala", "sinhalese", "සිංහල"}},
	{"km", "🇰🇭", nil, []string{"khm", "kmkh"}, []string{"khmer", "cambodian", "ភាសាខ្មែរ"}},
	{"lo", "🇱🇦", nil, []string{"lao", "lola"}, []string{"laotian", "ລາວ"}},
	{"my", "🇲🇲", nil, []string{"mya", "bur", "mymm"}, []string{"burmese", "myanmar", "မြန်မာ"}},
	{"uz", "🇺🇿", nil, []string{"uzb", "uzuz"}, []string{"uzbek", "ouzbek"}},
}

// Audio labels that never occur as ordinary movie-title words.
var titleUnambiguousAudio = map[string]string{
	// French language tags.
	"truefrench": "fr", "vff": "fr", "vfq": "fr", "vfi": "fr", "vof": "fr",
	"vf2": "fr", "vfb": "fr", "voq": "fr", "vfstfr": "fr", "frenchdub": "fr", "frenchdubbed": "fr", "frdub": "fr", "multifrench": "fr",
	// International *dub compounds and unambiguous dubbing terms.
	"engdub": "en", "engdubbed": "en", "englishdub": "en", "englishdubbed": "en",
	"gerdub": "de", "germandub": "de", "germandubbed": "de", "dedub": "de",
	"espdub": "es", "latdub": "es", "spanishdub": "es", "spanishdubbed": "es", "castellanodub": "es",
	"itadub": "it", "italiandub": "it", "italiandubbed": "it",
	"dublado": "pt", "ptdub": "pt", "brdub": "pt", "ptbrdub": "pt",
	"pldub": "pl", "polishdub": "pl", "polishdubbed": "pl", "lektor": "pl", "lektorpl": "pl", "pllektor": "pl", "dubbingpl": "pl",
	"jpndub": "ja", "japdub": "ja",
	"rusdub": "ru", "rudub": "ru", "russiandub": "ru", "russiandubbed": "ru",
	"kordub": "ko", "koreandub": "ko",
	"chinesedub": "zh", "国语": "zh", "國語": "zh", "粤语": "zh", "粵語": "zh", "中配": "zh",
	"hindidub": "hi", "hindidubbed": "hi", "hindub": "hi",
	"tamildub": "ta", "tamildubbed": "ta", "telugudub": "te", "telugudubbed": "te",
	"malayalamdub": "ml", "kannadadub": "kn", "bengalidub": "bn", "punjabidub": "pa", "urdudub": "ur",
	"trdub": "tr", "turkishdub": "tr", "dublaj": "tr", "trdublaj": "tr", "turkcedublaj": "tr",
	"nldub": "nl", "dutchdub": "nl",
	"swedub": "sv", "nordub": "no", "dandub": "da", "findub": "fi",
	"czdub": "cs", "csdub": "cs", "czdabing": "cs", "skdub": "sk", "skdabing": "sk",
	"hudub": "hu", "rodub": "ro", "grdub": "el", "ardub": "ar", "hebdub": "he",
	"ukrdub": "uk", "hrdub": "hr", "srdub": "sr", "bgdub": "bg",
	"thaidub": "th", "thdub": "th", "vidub": "vi", "iddub": "id",
	"fadub": "fa", "persiandub": "fa", "farsidub": "fa",
}

// International compound subtitle tokens (never imply spoken audio, except vfstfr above).
var subtitleCompoundTokens = map[string]string{
	"vostfr": "fr", "subfrench": "fr", "stfr": "fr", "vfstfr": "fr",
	"frsub": "fr", "frsubs": "fr", "fresub": "fr", "fresubs": "fr", "subfr": "fr", "subfre": "fr",
	"vose": "es", "vostes": "es", "subesp": "es", "subes": "es", "espsub": "es", "espsubs": "es",
	"spanishsub": "es", "spanishsubs": "es", "subspanish": "es", "sublatino": "es", "latsub": "es",
	"latinosub": "es", "sublat": "es", "subcastellano": "es", "castellanosub": "es", "subtitulado": "es", "subtitulada": "es",
	"vosta": "en", "vosten": "en", "omeu": "en", "engsub": "en", "engsubs": "en", "subeng": "en", "ensub": "en", "ensubs": "en",
	"esub": "en", "esubs": "en", "englishsub": "en", "englishsubs": "en", "suben": "en",
	"vostit": "it", "subita": "it", "itasub": "it", "itasubs": "it", "italiansub": "it", "subit": "it",
	"vostde": "de", "gersub": "de", "gersubs": "de", "subger": "de", "desub": "de", "desubs": "de", "subde": "de", "germansub": "de",
	"vostpt": "pt", "ptsub": "pt", "ptsubs": "pt", "subpt": "pt", "ptbrsub": "pt", "ptbrsubs": "pt", "brsub": "pt", "brsubs": "pt", "braziliansub": "pt", "legendado": "pt",
	"vostpl": "pl", "plsub": "pl", "plsubs": "pl", "subpl": "pl", "napisy": "pl", "napisypl": "pl", "plnapisy": "pl",
	"vostnl": "nl", "nlsub": "nl", "nlsubs": "nl", "subnl": "nl", "dutchsub": "nl",
	"rusub": "ru", "rusubs": "ru", "subru": "ru", "russub": "ru",
	"trsub": "tr", "trsubs": "tr", "subtr": "tr", "altyazi": "tr", "altyazili": "tr", "traltyazi": "tr", "turkcealtyazi": "tr",
	"arsub": "ar", "arsubs": "ar", "subar": "ar", "arabicsub": "ar", "مترجم": "ar",
	"swesub": "sv", "swesubs": "sv", "subswe": "sv",
	"norsub": "no", "norsubs": "no", "subnor": "no",
	"dansub": "da", "dansubs": "da", "subdan": "da",
	"finsub": "fi", "finsubs": "fi", "subfin": "fi",
	"czsub": "cs", "cssub": "cs", "subcz": "cs",
	"sksub": "sk", "subsk": "sk",
	"husub": "hu", "subhu": "hu",
	"rosub": "ro", "subro": "ro",
	"grsub": "el", "elsub": "el", "subgr": "el",
	"hebsub": "he", "subheb": "he",
	"ukrsub": "uk", "subukr": "uk",
	"bgsub": "bg", "hrsub": "hr", "srsub": "sr",
	"korsub": "ko", "subkor": "ko",
	"jpnsub": "ja", "japsub": "ja", "subjpn": "ja",
	"chisub": "zh", "chssub": "zh", "chtsub": "zh",
	"中字": "zh", "中文字幕": "zh", "双语字幕": "zh", "中英双字": "zh", "中英雙字": "zh",
	"简中": "zh", "繁中": "zh", "简繁": "zh", "简繁内封": "zh", "簡中": "zh", "簡繁": "zh", "簡繁內封": "zh",
	"thsub": "th", "thaisub": "th", "thaisubs": "th", "subthai": "th",
	"visub": "vi", "vietsub": "vi", "vietsubs": "vi", "subviet": "vi",
	"idsub": "id", "indosub": "id", "indosubs": "id", "subindo": "id",
	"malaysub": "ms", "submalay": "ms", "tagalogsub": "tl",
	"hinsub": "hi", "fasub": "fa", "persub": "fa", "farsub": "fa", "persiansub": "fa",
	"multisub": "multi", "multisubs": "multi", "msub": "multi", "msubs": "multi",
}

// 2-letter uppercase tokens safe in scoped titles (never lowercase/TitleCase words like "de", "en", "it", "no", "ru",
// nor collision-prone Roman numerals / media acronyms like "VI", "HR", "SL").
var titleUppercaseTwoLetter = map[string]string{
	"fr": "fr", "vf": "fr", "en": "en", "es": "es", "de": "de", "it": "it",
	"pt": "pt", "nl": "nl", "ru": "ru", "ja": "ja", "jp": "ja", "ko": "ko", "kr": "ko",
	"zh": "zh", "hi": "hi", "ar": "ar", "pl": "pl", "tr": "tr", "sv": "sv", "no": "no",
	"da": "da", "dk": "da", "fi": "fi", "cs": "cs", "cz": "cs", "sk": "sk", "hu": "hu",
	"ro": "ro", "el": "el", "gr": "el", "he": "he", "th": "th", "id": "id",
	"uk": "uk", "ua": "uk", "bg": "bg", "sr": "sr",
}

// Uppercase 2-letter tokens in multi-word structured descriptions that are common non-language words.
var structuredPhraseIgnoredTwoLetter = map[string]bool{
	"no": true, "or": true, "it": true, "is": true, "in": true, "at": true, "on": true,
	"of": true, "to": true, "by": true, "as": true, "an": true, "be": true, "do": true,
	"so": true, "he": true, "my": true, "id": true, "hi": true, "vo": true, "ad": true,
	"hd": true, "sd": true, "tv": true, "dv": true, "ts": true, "av": true, "us": true, "uk": true,
}

var (
	streamLanguageByCode         map[string]Language
	structuredLanguageExact      map[string]Language // Atomic codes, ISO, compact BCP-47, release tags, CLDR single-word names.
	structuredLanguagePhraseWord map[string]Language // Safe single words inside multi-word structured phrases (CLDR >= 4 Latin / non-Latin + release tags).
	structuredLanguageMultiWord  map[string]Language // Multi-word CLDR names (e.g. "brazilian portuguese", "simplified chinese").
	titleScopedAudio             map[string]Language // Collision-free full names & 3-letter codes for scoped titles.
)

func init() {
	streamLanguageByCode = make(map[string]Language, len(streamLanguageCatalog))
	structuredLanguageExact = make(map[string]Language, 2400)
	structuredLanguagePhraseWord = make(map[string]Language, 2200)
	structuredLanguageMultiWord = make(map[string]Language, 256)
	titleScopedAudio = make(map[string]Language, 256)

	for _, spec := range streamLanguageCatalog {
		entry := Language{Code: spec.Code, flag: spec.flag}
		streamLanguageByCode[spec.Code] = entry
		structuredLanguageExact[spec.Code] = entry
		for _, code := range spec.isoCodes {
			structuredLanguageExact[code] = entry
			titleScopedAudio[code] = entry
		}
		for _, code := range spec.structOnly {
			structuredLanguageExact[code] = entry
		}
		for _, name := range spec.titleNames {
			folded := foldLanguageToken(name)
			structuredLanguageExact[folded] = entry
			structuredLanguagePhraseWord[folded] = entry
			titleScopedAudio[folded] = entry
		}
	}
	// Regional uppercase aliases used in structured descriptions (e.g. "FR + QC").
	structuredLanguageExact["qc"] = streamLanguageByCode["fr"]
	structuredLanguageExact["vf"] = streamLanguageByCode["fr"]

	// Unambiguous release audio tags also apply in structured fields (e.g. VFF/VFQ/VOF/VFI, Dublado, Lektor).
	for token, code := range titleUnambiguousAudio {
		if entry, ok := streamLanguageByCode[code]; ok {
			structuredLanguageExact[token] = entry
			structuredLanguagePhraseWord[token] = entry
		}
	}
	// Regional 2-letter aliases in structured exact values.
	for alias, code := range map[string]string{"cz": "cs", "jp": "ja", "gr": "el", "ua": "uk", "dk": "da", "kr": "ko"} {
		structuredLanguageExact[alias] = streamLanguageByCode[code]
	}

	// Populate localized language names across major CLDR display locales so
	// structured source fields in any language work out of the box.
	cldrSingle, cldrMulti := model.CLDRLanguageNames()
	for key, code := range cldrSingle {
		entry, ok := streamLanguageByCode[code]
		if !ok {
			continue
		}
		if _, exists := structuredLanguageExact[key]; !exists {
			structuredLanguageExact[key] = entry
		}
		if _, exists := structuredLanguagePhraseWord[key]; !exists {
			structuredLanguagePhraseWord[key] = entry
		}
	}
	for key, code := range cldrMulti {
		if entry, ok := streamLanguageByCode[code]; ok {
			structuredLanguageMultiWord[key] = entry
		}
	}
}

// LanguageCode returns the language named by a whole value folded with
// model.FoldLanguageToken: a code, a localized name or a release tag.
func LanguageCode(folded string) string {
	return cmp.Or(structuredLanguageExact[folded].Code, structuredLanguageMultiWord[folded].Code)
}

// LanguageWord does the same for text where a short code could be an ordinary word.
func LanguageWord(folded string) string {
	return cmp.Or(structuredLanguagePhraseWord[folded].Code, structuredLanguageMultiWord[folded].Code)
}

func foldLanguageToken(s string) string { return model.FoldLanguageToken(s) }

func isAllCapsToken(s string) bool {
	hasLetter := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			hasLetter = true
			if !unicode.IsUpper(r) {
				return false
			}
		}
	}
	return hasLetter
}

func streamLanguageForCode(code string) Language {
	if code == "multi" {
		return Language{Code: "multi"}
	}
	if entry, ok := streamLanguageByCode[code]; ok {
		return entry
	}
	return Language{Code: code}
}

type languageSet struct {
	items []Language
	seen  map[string]bool
}

func (s *languageSet) add(lang Language) {
	if lang.Code == "" {
		return
	}
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if !s.seen[lang.Code] {
		s.items = append(s.items, lang)
		s.seen[lang.Code] = true
	}
}

func (s *languageSet) addCode(code string) {
	s.add(streamLanguageForCode(code))
}

func NormalizeOriginalLanguage(raw string) string {
	code := strings.ToLower(strings.TrimSpace(raw))
	if code == "" {
		return ""
	}
	if base, _, ok := strings.Cut(code, "-"); ok {
		code = base
	}
	if base, _, ok := strings.Cut(code, "_"); ok {
		code = base
	}
	switch code {
	case "xx", "und", "zxx", "mul", "mis":
		return ""
	case "cn":
		// TMDB uses "cn" for Cantonese.
		return "zh"
	case "sh":
		return "sr"
	case "mo":
		return "ro"
	case "iw":
		return "he"
	case "in":
		return "id"
	case "ji":
		return "yi"
	}
	normalized := model.NormalizeLanguage(code)
	if normalized == "" || normalized == "xx" || normalized == "und" || normalized == "zxx" || normalized == "mul" || normalized == "mis" {
		return ""
	}
	if len(normalized) == 3 && normalized >= "qaa" && normalized <= "qtz" {
		return ""
	}
	return normalized
}

func hasConcreteLanguage(items []Language) bool {
	for _, item := range items {
		if item.Code != "" && item.Code != "multi" {
			return true
		}
	}
	return false
}

var englishLanguageNameCache sync.Map

func cachedEnglishLanguageName(code string) string {
	if cached, ok := englishLanguageNameCache.Load(code); ok {
		return cached.(string)
	}
	label := display.English.Languages().Name(language.Make(code))
	englishLanguageNameCache.Store(code, label)
	return label
}

func LanguageNames(languages []Language) string {
	labels := make([]string, 0, len(languages))
	for _, item := range languages {
		label := "MULTI"
		if item.Code != "multi" {
			// Short codes such as EN and SR are also service aliases in
			// aggregators. Keep audio names unambiguous without changing the
			// normalized language evidence used for filtering.
			label = cachedEnglishLanguageName(item.Code)
		}
		labels = append(labels, label)
	}
	return strings.Join(labels, " / ")
}

func LanguageLabel(languages []Language) string {
	flags := []string{}
	for _, item := range languages {
		if item.flag != "" {
			flags = append(flags, item.flag)
		}
	}
	return strings.TrimSpace(LanguageNames(languages) + " " + strings.Join(flags, " "))
}
