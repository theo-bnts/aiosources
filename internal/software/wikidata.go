package software

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// WikidataIconQuery lists the software items that have an image: those with a
// version or an operating system, and the instances of the main software classes.
// More classes add few items and exceed the time limit of the service. Video
// games have their own catalog. Icons rank before logos.
const WikidataIconQuery = `SELECT DISTINCT ?item ?rank ?file WHERE {
 { ?item wdt:P348 [] } UNION { ?item wdt:P306 [] } UNION {
  VALUES ?class { wd:Q7397 wd:Q166142 wd:Q341 wd:Q218616 }
  ?item wdt:P31 ?class
 }
 VALUES (?property ?rank) { (wdt:P8972 1) (wdt:P2910 2) (wdt:P154 3) }
 ?item ?property ?file
 MINUS { ?item wdt:P31 wd:Q7889 }
 MINUS { ?item wdt:P5794 [] }
}`

// Wikimedia thumbnails exist in a few widths only. This one fits the largest
// cover on a high-density screen.
const commonsThumbnailWidth = "250"

const maxWikimediaResponseBytes = 32 << 20 // 32 MiB JSON guard

var wikidataItemRE = regexp.MustCompile(`^http://www\.wikidata\.org/entity/(Q[1-9][0-9]{0,11})$`)

// WikidataIconItem is one software item and the names of its Wikimedia Commons
// images, the preferred one first.
type WikidataIconItem struct {
	ID    string
	Files []string
	Hash  string
}

// WikidataNames holds the English names of an item.
type WikidataNames struct {
	Name    string
	Aliases []string
}

// ParseWikidataIconItems reads the answer to WikidataIconQuery, ordered by item.
func ParseWikidataIconItems(r io.Reader) ([]WikidataIconItem, error) {
	type value struct {
		Value string `json:"value"`
	}
	var payload struct {
		Results struct {
			Bindings []struct {
				Item value `json:"item"`
				Rank value `json:"rank"`
				File value `json:"file"`
			} `json:"bindings"`
		} `json:"results"`
	}
	if err := decodeWikimedia(r, &payload); err != nil {
		return nil, fmt.Errorf("decode wikidata items: %w", err)
	}
	ranked := map[string][]string{}
	for _, row := range payload.Results.Bindings {
		item := wikidataItemRE.FindStringSubmatch(row.Item.Value)
		_, path, ok := strings.Cut(row.File.Value, "/wiki/Special:FilePath/")
		file, err := url.PathUnescape(path)
		if item == nil || !ok || err != nil || file == "" || strings.Contains(file, "|") {
			continue
		}
		ranked[item[1]] = append(ranked[item[1]], row.Rank.Value+file)
	}
	if len(ranked) == 0 {
		return nil, errors.New("wikidata returned no software item")
	}
	items := make([]WikidataIconItem, 0, len(ranked))
	for _, id := range slices.Sorted(maps.Keys(ranked)) {
		files := ranked[id]
		slices.Sort(files)
		sum := sha256.Sum256([]byte(strings.Join(files, "\x00")))
		item := WikidataIconItem{ID: id, Hash: hex.EncodeToString(sum[:])}
		for _, file := range files {
			if name := file[1:]; !slices.Contains(item.Files, name) {
				item.Files = append(item.Files, name)
			}
		}
		items = append(items, item)
	}
	return items, nil
}

// CommonsImageQuery asks Wikimedia Commons for the thumbnail, the size and the
// license of up to 50 images.
func CommonsImageQuery(files []string) url.Values {
	return url.Values{
		"action": {"query"}, "format": {"json"}, "formatversion": {"2"},
		"titles": {"File:" + strings.Join(files, "|File:")},
		"prop":   {"imageinfo"}, "iiprop": {"url|size|mime|extmetadata"},
		"iiurlwidth": {commonsThumbnailWidth}, "iiextmetadatafilter": {"AttributionRequired"},
	}
}

// ParseCommonsImages returns the icon reference of each image that can stand for
// an application: free of any credit, neither a banner nor a column, and large
// enough to have a thumbnail.
func ParseCommonsImages(r io.Reader) (map[string]string, error) {
	var payload struct {
		Query *struct {
			Pages []struct {
				Title  string `json:"title"`
				Images []struct {
					Width     int             `json:"width"`
					Height    int             `json:"height"`
					MIME      string          `json:"mime"`
					Thumbnail string          `json:"thumburl"`
					Metadata  json.RawMessage `json:"extmetadata"`
				} `json:"imageinfo"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := decodeWikimedia(r, &payload); err != nil {
		return nil, fmt.Errorf("decode commons images: %w", err)
	}
	if payload.Query == nil {
		return nil, errors.New("commons answer contains no images")
	}
	refs := map[string]string{}
	for _, page := range payload.Query.Pages {
		for _, image := range page.Images {
			var license struct {
				AttributionRequired struct {
					Value string `json:"value"`
				} `json:"AttributionRequired"`
			}
			// An image without license metadata has an empty list here.
			if json.Unmarshal(image.Metadata, &license) != nil || license.AttributionRequired.Value != "false" {
				continue
			}
			if !slices.Contains([]string{"image/svg+xml", "image/png", "image/jpeg"}, image.MIME) ||
				10*max(image.Width, image.Height) > 16*min(image.Width, image.Height) {
				continue
			}
			if ref := commonsIconRef(image.Thumbnail); ref != "" {
				refs[strings.TrimPrefix(page.Title, "File:")] = ref
			}
		}
	}
	return refs, nil
}

func commonsIconRef(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "thumb.wikimedia.org" {
		return ""
	}
	path, ok := strings.CutPrefix(u.EscapedPath(), "/wikipedia/commons/thumb/")
	if !ok {
		return ""
	}
	return ValidIconRef(IconProviderWikidata + ":" + path)
}

// WikidataNamesQuery asks Wikidata for the English names of up to 50 items. Names
// that are the same in every language have the code "mul".
func WikidataNamesQuery(ids []string) url.Values {
	return url.Values{
		"action": {"wbgetentities"}, "format": {"json"}, "formatversion": {"2"},
		"ids": {strings.Join(ids, "|")}, "props": {"labels|aliases"}, "languages": {"en|mul"},
	}
}

// ParseWikidataNames returns the names of each item by its identifier.
func ParseWikidataNames(r io.Reader) (map[string]WikidataNames, error) {
	type term struct {
		Value string `json:"value"`
	}
	var payload struct {
		Entities map[string]struct {
			Labels  map[string]term   `json:"labels"`
			Aliases map[string][]term `json:"aliases"`
		} `json:"entities"`
	}
	if err := decodeWikimedia(r, &payload); err != nil {
		return nil, fmt.Errorf("decode wikidata names: %w", err)
	}
	if len(payload.Entities) == 0 {
		return nil, errors.New("wikidata answer contains no names")
	}
	names := make(map[string]WikidataNames, len(payload.Entities))
	for id, entity := range payload.Entities {
		var all []string
		for _, language := range []string{"en", "mul"} {
			if label := entity.Labels[language].Value; label != "" {
				all = append(all, label)
			}
		}
		if len(all) == 0 {
			continue
		}
		for _, language := range []string{"en", "mul"} {
			for _, alias := range entity.Aliases[language] {
				all = append(all, alias.Value)
			}
		}
		names[id] = WikidataNames{Name: all[0], Aliases: all[1:]}
	}
	return names, nil
}

func decodeWikimedia(r io.Reader, payload any) error {
	limited := &io.LimitedReader{R: r, N: maxWikimediaResponseBytes + 1}
	dec := json.NewDecoder(limited)
	if err := dec.Decode(payload); err != nil {
		return err
	}
	if limited.N == 0 {
		return errors.New("response exceeds size limit")
	}
	return requireJSONEnd(dec)
}
