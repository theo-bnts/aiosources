package matching

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestSoftwareIdentificationMatchesAndPreventsCollisions(t *testing.T) {
	pixelweave := model.AIOWork{
		ID:           100,
		Type:         "software",
		SoftwareKey:  "cpe:a:example:pixelweave",
		DisplayTitle: "Example Pixelweave",
		Titles:       []string{"Example Pixelweave", "Pixelweave"},
		Software: model.SoftwareInformation{
			Vendor:    "Example",
			Platforms: []string{"windows", "macos"},
			NVDCPE:    "cpe:2.3:a:example:pixelweave",
		},
	}
	vlc := model.AIOWork{
		ID:           101,
		Type:         "software",
		SoftwareKey:  "winget:videolan.vlc",
		DisplayTitle: "VLC media player",
		Titles:       []string{"VLC media player", "VLC"},
		Software: model.SoftwareInformation{
			Vendor:       "VideoLAN",
			Platforms:    []string{"windows", "macos", "linux"},
			WinGetID:     "VideoLAN.VLC",
			HomebrewCask: "vlc",
			NVDCPE:       "cpe:2.3:a:videolan:vlc_media_player",
			IconRef:      "vlc",
			HasIcon:      true,
		},
	}
	arcQ3 := model.AIOWork{
		ID:           102,
		Type:         "software",
		SoftwareKey:  "cpe:a:exampleaudio:arc_q_3",
		DisplayTitle: "ExampleAudio Arc-Q 3",
		Titles:       []string{"ExampleAudio Arc-Q 3"},
		Software: model.SoftwareInformation{
			Vendor:    "ExampleAudio",
			Platforms: []string{"windows", "macos"},
			NVDCPE:    "cpe:2.3:a:exampleaudio:arc_q_3",
		},
	}
	arcQ2 := model.AIOWork{
		ID:           103,
		Type:         "software",
		SoftwareKey:  "cpe:a:exampleaudio:arc_q_2",
		DisplayTitle: "ExampleAudio Arc-Q 2",
		Titles:       []string{"ExampleAudio Arc-Q 2"},
		Software: model.SoftwareInformation{
			Vendor:    "ExampleAudio",
			Platforms: []string{"windows", "macos"},
			NVDCPE:    "cpe:2.3:a:exampleaudio:arc_q_2",
		},
	}

	for _, tc := range []struct {
		name   string
		record model.AIORecord
		works  []model.AIOWork
		want   string
		wantID int64
	}{
		{
			name:   "year-bearing Example Pixelweave matches software instead of video",
			record: model.AIORecord{Title: "Example.Pixelweave.2025.v26.0.Multilingual.x64"},
			works:  []model.AIOWork{pixelweave},
			want:   "matched",
			wantID: 100,
		},
		{
			name:   "verified WinGet ID matches directly",
			record: model.AIORecord{Title: "VLC Setup.exe", SoftwareHints: model.SoftwareHints{Kind: "pc", WinGetID: "VideoLAN.VLC"}},
			works:  []model.AIOWork{vlc},
			want:   "matched",
			wantID: 101,
		},
		{
			name:   "verified Homebrew Cask matches directly",
			record: model.AIORecord{Title: "VLC macOS DMG", SoftwareHints: model.SoftwareHints{Kind: "mac", HomebrewCask: "vlc"}},
			works:  []model.AIOWork{vlc},
			want:   "matched",
			wantID: 101,
		},
		{
			name:   "audio plugin with AAX matches software Arc-Q 3 and not Arc-Q 2",
			record: model.AIORecord{Title: "ExampleAudio.Arc-Q.3.v3.24.VST3.AU.AAX.macOS"},
			works:  []model.AIOWork{arcQ2, arcQ3},
			want:   "matched",
			wantID: 102,
		},
		{
			name:   "bundle collection requires manual review",
			record: model.AIORecord{Title: "Example.Master.Collection.2025.Win64"},
			works:  []model.AIOWork{pixelweave},
			want:   "unmatched",
		},
		{
			name:   "software information pending waits without guessing",
			record: model.AIORecord{Title: "Example.Pixelweave.2025.v26.0.Multilingual.x64", SoftwareInformationPending: true},
			works:  []model.AIOWork{pixelweave},
			want:   "unmatched",
		},
		{
			name:   "contradicting explicit vendor is rejected",
			record: model.AIORecord{Title: "Pixelweave.v26.0.x64", SoftwareHints: model.SoftwareHints{Vendor: "OtherCorp"}},
			works:  []model.AIOWork{pixelweave},
			want:   "unmatched",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Decide(tc.record, func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
				if filter.Type != "software" {
					t.Fatalf("expected software filter type, got %q", filter.Type)
				}
				return tc.works, false, nil
			})
			if err != nil || res.Status != tc.want {
				t.Fatalf("status=%q want=%q reason=%q err=%v", res.Status, tc.want, res.Reason, err)
			}
			if tc.want == "matched" && (res.Work == nil || res.Work.ID != tc.wantID) {
				t.Fatalf("unexpected winner: %+v wantID=%d", res.Work, tc.wantID)
			}
		})
	}

	// Verify PC game (category 4050 or a game storefront) NEVER gets routed to software.
	for _, gameRec := range []model.AIORecord{
		{Title: "Solartrail.2093.v2.1.x64-GOG"},
		{Title: "Cloud.Kite.2.Win64", GameHints: model.GameHints{Categories: []int{4050}}, SoftwareHints: model.SoftwareHints{Categories: []int{4050}}},
	} {
		if parsed := ParseSoftwareRelease(gameRec); parsed.Kind != "" {
			t.Fatalf("PC game falsely parsed as software: %q -> %+v", gameRec.Title, parsed)
		}
	}

	// Verify ParseID for software resources and multi-file selection.
	res, err := release.ParseID("software:winget:videolan.vlc", "software")
	if err != nil || res.Kind != "software" || res.ID != "winget:videolan.vlc" || res.Type != "software" {
		t.Fatalf("ParseID software failed: %+v %v", res, err)
	}
	if _, err = release.ParseID("software:../evil", "software"); err == nil {
		t.Fatal("invalid software key accepted by ParseID")
	}
	files := []model.AIOFile{
		{Path: "vlc-3.0.21-win64.exe", Size: 42_000_000},
		{Path: "README.txt", Size: 1024},
	}
	chosen, ok := release.SelectFile(files, res)
	if !ok || chosen.Path != "vlc-3.0.21-win64.exe" {
		t.Fatalf("single installer file was not selected: %+v %v", chosen, ok)
	}
}

func TestSoftwarePlatformPrefixIsNotATitle(t *testing.T) {
	work := model.AIOWork{ID: 7, Type: "software", DisplayTitle: "Example Editor", Software: model.SoftwareInformation{Platforms: []string{"windows"}}}
	for _, tc := range []struct {
		title    string
		overflow bool
		want     string
	}{
		{"[Windows] Example Editor 1.2.3", false, "matched"},
		{"(Windows) Example Editor 1.2.3", true, "ambiguous"},
		{"[Android] Example Editor 1.2.3 APK", false, "unmatched"},
		{"[Linux] Example Editor 1.2.3", false, "matched"},
		{"[Windows] Example Editor Enterprise 1.2.3", false, "matched"},
		{"[Linux] Example Editor Enterprise 1.2.3", false, "unmatched"},
		{"[Windows] Example Editor 2 v1.2.3", false, "unmatched"},
	} {
		r := model.AIORecord{Title: tc.title, SoftwareHints: model.SoftwareHints{Kind: "pc"}}
		res, err := Decide(r, func(f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
			if f.Type != "software" {
				t.Fatal(f)
			}
			return []model.AIOWork{work}, tc.overflow, nil
		})
		if err != nil || res.Status != tc.want || (res.Work != nil) != (tc.want == "matched") {
			t.Errorf("%s: %s (%v)", tc.title, res.Status, err)
		}
	}
}

func TestSoftwareReadingsAreDecidedByTheCatalog(t *testing.T) {
	app := func(id int64, key, vendor, platform, title string, aliases ...string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "software", SoftwareKey: key, DisplayTitle: title, Titles: append([]string{title}, aliases...), Software: model.SoftwareInformation{Vendor: vendor, Platforms: []string{platform}}}
	}
	editor := app(1, "winget:example.editor", "Example", "windows", "Example Editor")
	for _, tc := range []struct {
		name, title string
		works       []model.AIOWork
		want        string
		id          int64
	}{
		{"edition", "Example Editor Professional 4.2.1 x64", []model.AIOWork{editor}, "matched", 1},
		{"listed edition", "Example Editor Professional 4.2.1 x64", []model.AIOWork{editor, app(2, "winget:example.editor.professional", "Example", "windows", "Example Editor Professional")}, "matched", 2},
		{"major version", "Example Editor 4.2.1 x64", []model.AIOWork{editor, app(2, "winget:example.editor.4", "Example", "windows", "Example Editor 4"), app(3, "winget:example.editor.3", "Example", "windows", "Example Editor 3")}, "matched", 2},
		{"another major version", "Example Editor 5.1.0 x64", []model.AIOWork{app(3, "winget:example.editor.3", "Example", "windows", "Example Editor 3")}, "unmatched", 0},
		{"two registries", "Example Editor 4.2.1 x64", []model.AIOWork{app(1, "cpe:a:example:editor", "Example", "windows", "Example Editor"), app(2, "winget:example.editor", "Example", "windows", "Example Editor")}, "matched", 2},
		{"two vendors", "Shared Editor 4.2.1 x64", []model.AIOWork{app(1, "winget:first.sharededitor", "First", "windows", "Shared Editor"), app(2, "winget:second.sharededitor", "Second", "windows", "Shared Editor")}, "ambiguous", 0},
		{"named vendor", "Second Shared Editor 4.2.1 x64", []model.AIOWork{app(1, "winget:first.sharededitor", "First", "windows", "Shared Editor"), app(2, "winget:second.sharededitor", "Second", "windows", "Shared Editor")}, "matched", 2},
		{"generic alias", "Studio 4.2.1", []model.AIOWork{app(1, "winget:example.creator", "Example", "windows", "Example Creator", "Studio")}, "unmatched", 0},
		{"mobile homonym", "Example Notes 4.2.1 [Android] APK", []model.AIOWork{app(1, "winget:vendor.examplenotes", "Vendor", "windows", "Example Notes")}, "unmatched", 0},
		{"mobile app of the brand", "Example 4.2.1 [Android] APK", []model.AIOWork{app(1, "winget:example.example", "Example", "windows", "Example")}, "matched", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := model.AIORecord{Title: tc.title, SoftwareHints: model.SoftwareHints{Kind: "pc"}}
			result, err := Decide(record, catalogOf(tc.works...))
			if err != nil || result.Status != tc.want || result.Work != nil && result.Work.ID != tc.id {
				t.Fatal(result.Status, result.Reason, result.Work, err)
			}
		})
	}
}

// Registries publish one package per major or minor version of a product.
func TestSoftwarePackagesOfOneVersion(t *testing.T) {
	minor := []model.AIOWork{
		windowsProduct(1, "winget:samplelang.samplelang.3.12", "Samplelang 3.12", "Samplelang"),
		windowsProduct(2, "winget:samplelang.samplelang.3.11", "Samplelang 3.11", "Samplelang"),
	}
	untitled := []model.AIOWork{
		windowsProduct(1, "winget:samplesoft.runtime.3.12", "Example Runtime"),
		windowsProduct(2, "winget:samplesoft.runtime.3.11", "Example Runtime"),
	}
	major := []model.AIOWork{
		windowsProduct(1, "winget:samplesoft.database.16", "Example Database 16", "Example Database"),
		windowsProduct(2, "winget:samplesoft.database.15", "Example Database 15", "Example Database"),
	}
	for _, tc := range []struct {
		title string
		works []model.AIOWork
		want  int64
	}{
		{"Samplelang 3.12.4 x64", minor, 1},
		{"Samplelang.v3.11.9.Win64", minor, 2},
		{"Samplelang 3.12 x64", minor, 1},
		{"Samplelang 3.10.1 x64", minor, 0},
		{"Example Runtime 3.12.4 x64", untitled, 1},
		{"Example Runtime 3.11.9 x64", untitled, 2},
		{"Example Database 16.2 x64", major, 1},
		{"Example Database 15.4.1 x64", major, 2},
	} {
		r := model.AIORecord{Title: tc.title, SoftwareHints: model.SoftwareHints{Categories: []int{4000, 4010}}}
		result, err := Decide(r, func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) { return tc.works, false, nil })
		if err != nil {
			t.Fatal(err)
		}
		var got int64
		if result.Work != nil {
			got = result.Work.ID
		}
		if got != tc.want {
			t.Errorf("%s: linked to %d (%s), want %d", tc.title, got, result.Reason, tc.want)
		}
	}
}
