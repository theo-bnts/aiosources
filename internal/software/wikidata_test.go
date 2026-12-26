package software

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestWikidataIconItemsRankTheirImages(t *testing.T) {
	row := func(item, rank, file string) string {
		return fmt.Sprintf(`{"item":{"value":"http://www.wikidata.org/entity/%s"},"rank":{"value":"%s"},"file":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/%s"}}`, item, rank, file)
	}
	parse := func(rows ...string) []WikidataIconItem {
		t.Helper()
		items, err := ParseWikidataIconItems(strings.NewReader(`{"results":{"bindings":[` + strings.Join(rows, ",") + `]}}`))
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	items := parse(row("Q2", "3", "Logo.svg"), row("Q1", "3", "A%20logo%20%2B.svg"), row("Q1", "1", "Small.png"), row("Q1", "2", "Small.png"), row("P5", "1", "Other.png"), row("Q6", "1", "Bad|name.png"))
	if len(items) != 2 || items[0].ID != "Q1" || !reflect.DeepEqual(items[0].Files, []string{"Small.png", "A logo +.svg"}) || items[1].ID != "Q2" {
		t.Fatalf("unexpected items: %+v", items)
	}
	if same := parse(row("Q1", "2", "Small.png"), row("Q1", "1", "Small.png"), row("Q1", "3", "A%20logo%20%2B.svg")); same[0].Hash != items[0].Hash {
		t.Fatal("the order of the answer changed an item")
	}
	if changed := parse(row("Q1", "2", "Small.png"), row("Q1", "3", "A%20logo%20%2B.svg")); changed[0].Hash == items[0].Hash {
		t.Fatal("a new preferred image left the item unchanged")
	}
	for _, bad := range []string{``, `{}`, `{"results":{"bindings":[]}}`, `{"results":{"bindings":[` + row("Q1", "1", "Cut.png"), `{"results":{"bindings":[` + row("Q1", "1", "Failed.png") + `]}} timeout`} {
		if items, err := ParseWikidataIconItems(strings.NewReader(bad)); err == nil {
			t.Fatalf("accepted %q: %+v", bad, items)
		}
	}
}

func TestCommonsImagesKeepFreeSquareThumbnails(t *testing.T) {
	image := func(title string, width, height int, mime, thumbnail, metadata string) string {
		return fmt.Sprintf(`{"title":"File:%s","imageinfo":[{"width":%d,"height":%d,"mime":"%s","thumburl":"%s","extmetadata":%s}]}`, title, width, height, mime, thumbnail, metadata)
	}
	thumb := func(name string) string {
		return "https://thumb.wikimedia.org/wikipedia/commons/thumb/a/ab/" + name + "/250px-" + name + ".png?utm_source=example"
	}
	free, credited := `{"AttributionRequired":{"value":"false"}}`, `{"AttributionRequired":{"value":"true"}}`
	refs, err := ParseCommonsImages(strings.NewReader(`{"query":{"pages":[` + strings.Join([]string{
		image("Free icon (2026).svg", 48, 40, "image/svg+xml", thumb("Free_icon_%282026%29.svg"), free),
		image("Credited.svg", 48, 48, "image/svg+xml", thumb("Credited.svg"), credited),
		image("Unknown license.svg", 48, 48, "image/svg+xml", thumb("Unknown_license.svg"), `[]`),
		image("Banner.svg", 320, 100, "image/svg+xml", thumb("Banner.svg"), free),
		image("Column.svg", 100, 320, "image/svg+xml", thumb("Column.svg"), free),
		image("Moving.gif", 480, 480, "image/gif", thumb("Moving.gif"), free),
		image("Tiny.png", 64, 64, "image/png", "https://upload.wikimedia.org/wikipedia/commons/a/ab/Tiny.png", free),
		image("Elsewhere.png", 480, 480, "image/png", "https://evil.example/wikipedia/commons/thumb/a/ab/Elsewhere.png/250px-Elsewhere.png", free),
		`{"title":"File:Deleted.png","missing":true}`,
	}, ",") + `]}}`))
	want := map[string]string{"Free icon (2026).svg": "wikidata:a/ab/Free_icon_%282026%29.svg/250px-Free_icon_%282026%29.svg.png"}
	if err != nil || !reflect.DeepEqual(refs, want) {
		t.Fatalf("unexpected images: %v %v", refs, err)
	}
	if refs, err := ParseCommonsImages(strings.NewReader(`{"error":{"code":"ratelimited"}}`)); err == nil {
		t.Fatalf("a refused answer was read as an empty one: %v", refs)
	}
}

func TestWikidataNamesPreferEnglish(t *testing.T) {
	names, err := ParseWikidataNames(strings.NewReader(`{"entities":{
		"Q1":{"labels":{"mul":{"value":"Pixelweave"},"en":{"value":"Pixelweave Studio"}},"aliases":{"en":[{"value":"Example Pixelweave"}],"mul":[{"value":"PW"}]}},
		"Q2":{"labels":{"mul":{"value":"Notes"}},"aliases":{}},
		"Q3":{"labels":{},"aliases":{"en":[{"value":"Unnamed"}]}}}}`))
	if err != nil || !reflect.DeepEqual(names, map[string]WikidataNames{
		"Q1": {Name: "Pixelweave Studio", Aliases: []string{"Pixelweave", "Example Pixelweave", "PW"}},
		"Q2": {Name: "Notes", Aliases: []string{}},
	}) {
		t.Fatalf("unexpected names: %+v %v", names, err)
	}
	if names, err := ParseWikidataNames(strings.NewReader(`{"error":{"code":"no-such-entity"}}`)); err == nil {
		t.Fatalf("a refused answer was read as an empty one: %v", names)
	}
}

func TestProductsWithoutPackageIconBorrowOne(t *testing.T) {
	entry := func(source, id, vendor, name, version string) SourceEntry {
		return SourceEntry{Source: source, ExternalID: id, Name: name, Vendor: vendor, VendorNorm: VendorNorm(vendor), ProductNorm: ProductNorm(name, vendor), LatestVersion: version, Platforms: []string{"windows"}}
	}
	nvd := func(vendor, product, name string) SourceEntry {
		return entry("nvd", "cpe:2.3:a:"+vendor+":"+product, HumanizeCPEToken(vendor), name, "")
	}
	cask := func(token, name, site string) SourceEntry {
		e := entry("homebrew", token, "", name, "1.0")
		e.HomepageKey = CanonicalHomepageKey(site)
		return e
	}
	wikidata := func(id, name string, aliases ...string) IconEntry {
		return IconEntry{Provider: IconProviderWikidata, ExternalID: id, Name: name, Aliases: aliases, IconRef: "wikidata:a/ab/" + id + ".svg/250px-" + id + ".svg.png"}
	}
	caskflow := func(token string) IconEntry {
		return IconEntry{Provider: IconProviderCaskFlow, ExternalID: token, IconRef: "caskflow:" + token}
	}
	const wikidataRef = "wikidata:a/ab/%s.svg/250px-%[1]s.svg.png"
	entries := []SourceEntry{
		entry("winget", "Acmesoft.Snapdraw.2025", "Acmesoft", "Snapdraw 2025", "25.0"),
		entry("winget", "Acmesoft.Snapdraw.2026", "Acmesoft", "Snapdraw 2026", "26.0"),
		nvd("acmesoft", "snapdraw", "Acmesoft Snapdraw"),
		nvd("unrelated", "snapdraw", "Unrelated Snapdraw"),
		cask("sketchhouse", "Sketchhouse", "https://www.trimbly.example/"),
		nvd("trimbly", "sketchhouse_2024", "Trimbly Sketchhouse 2024"),
		entry("winget", "TopLabs.TopPhoto", "Top Labs LLC", "Top Photo", "1.0"),
		nvd("acmesoft", "luminair", "Acmesoft Luminair CC"),
		nvd("acmesoft", "darkroom", "Acmesoft Darkroom"),
		nvd("acmesoft", "tips", "Acmesoft Tips"),
		nvd("getpixelweave", "pixelweave", "Pixelweave"),
		nvd("twin", "twinapp", "Twinapp"),
	}
	icons := []IconEntry{
		{Provider: IconProviderWinGet, ExternalID: "acmesoft.snapdraw.2025", IconRef: "winget:" + strings.Repeat("a", 64) + ".png"},
		{Provider: IconProviderWinGet, ExternalID: "acmesoft.snapdraw.2026", IconRef: "winget:" + strings.Repeat("b", 64) + ".png"},
		caskflow("sketchhouse"), caskflow("top-photo"),
		wikidata("q1", "Acmesoft Luminair"), wikidata("q2", "Acmesoft Photo Darkroom", "Acmesoft Darkroom"), wikidata("q3", "Tips"),
		wikidata("q4", "Pixelweave"), wikidata("q5", "Twinapp"), wikidata("q6", "Twinapp"), wikidata("q7", "Acmesoft Snapdraw"),
	}
	want := map[string]string{
		"winget:acmesoft.snapdraw.2025":  "winget:" + strings.Repeat("a", 64) + ".png",
		"winget:acmesoft.snapdraw.2026":  "winget:" + strings.Repeat("b", 64) + ".png",
		"cpe:a:acmesoft:snapdraw":        "winget:" + strings.Repeat("b", 64) + ".png", // latest version of the same maker, before Wikidata
		"cpe:a:unrelated:snapdraw":       "",                                           // same name, other maker
		"brew:sketchhouse":               "caskflow:sketchhouse",
		"cpe:a:trimbly:sketchhouse_2024": "caskflow:sketchhouse", // the website names the maker
		"winget:toplabs.topphoto":        "caskflow:top-photo",   // its cask is disabled
		"cpe:a:acmesoft:luminair":        fmt.Sprintf(wikidataRef, "q1"),
		"cpe:a:acmesoft:darkroom":        fmt.Sprintf(wikidataRef, "q2"),
		"cpe:a:acmesoft:tips":            "", // a common word without its maker
		"cpe:a:getpixelweave:pixelweave": fmt.Sprintf(wikidataRef, "q4"),
		"cpe:a:twin:twinapp":             "", // two items share the name
	}
	merged, stats := MergeCatalog(entries, icons, defaultSelection())
	matched := int64(0)
	for _, m := range merged {
		ref, expected := want[m.SoftwareKey]
		if !expected || m.Info.IconRef != ref || m.Info.HasIcon != (ref != "") {
			t.Errorf("%s has icon %q, want %q", m.SoftwareKey, m.Info.IconRef, ref)
		}
		if ref != "" {
			matched++
		}
		if m.SoftwareKey == "cpe:a:trimbly:sketchhouse_2024" && (m.Info.HomebrewCask != "" || len(m.ExternalIDs) != 1) {
			t.Errorf("a borrowed icon brought its identifiers: %+v", m)
		}
	}
	if len(merged) != len(want) || stats.IconsMatched != matched {
		t.Fatalf("unexpected catalog: %d products, %+v", len(merged), stats)
	}
	if off, _ := MergeCatalog(entries, icons, ImportSelection{IncludeNVD: true, Platforms: DefaultPlatforms}); off[0].Info.HasIcon {
		t.Fatal("disabled icons were matched")
	}
}
