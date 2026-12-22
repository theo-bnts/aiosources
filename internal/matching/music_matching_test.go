package matching

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestMusicIdentificationMatchesIdentifiersArtistAlbumAndRejectsConflicts(t *testing.T) {
	rgID := "11111111-2222-3333-4444-555555555555"
	work := model.AIOWork{
		ID:           10,
		Type:         "music",
		MusicBrainz:  rgID,
		DisplayTitle: "Neon Horizon",
		Titles:       []string{"Neon Horizon"},
		Years:        []int{2024},
		Music: model.MusicInformation{
			PrimaryType:    "Album",
			Artists:        []string{"Synthetic Duo"},
			ArtistAliases:  []string{"Synth Duo"},
			Labels:         []string{"Orbit Records"},
			CatalogNumbers: []string{"ORB-042"},
			Barcodes:       []string{"0123456789012"},
			DiscogsIDs:     []string{"master:990000042", "release:99001"},
			WikidataID:     "Q990000042",
			HasCover:       true,
		},
	}

	for _, tc := range []struct {
		name   string
		record model.AIORecord
		works  []model.AIOWork
		want   string
	}{
		{
			name:   "exact artist album and year",
			record: model.AIORecord{Title: "Synthetic Duo - Neon Horizon (2024) [FLAC]", MusicHints: model.MusicHints{Categories: []int{3040}}},
			works:  []model.AIOWork{work},
			want:   "matched",
		},
		{
			name:   "verified MusicBrainz ID",
			record: model.AIORecord{Title: "Unknown Release [FLAC]", MusicBrainz: rgID, MusicHints: model.MusicHints{Kind: "lossless", MBID: rgID}},
			works:  []model.AIOWork{work},
			want:   "matched",
		},
		{
			name:   "verified Discogs master ID",
			record: model.AIORecord{Title: "Neon Horizon [FLAC]", MusicHints: model.MusicHints{Kind: "lossless", DiscogsID: "m990000042"}},
			works:  []model.AIOWork{work},
			want:   "matched",
		},
		{
			name:   "verified Wikidata ID",
			record: model.AIORecord{Title: "Neon Horizon [MP3]", MusicHints: model.MusicHints{Kind: "mp3", WikidataID: "Q990000042"}},
			works:  []model.AIOWork{work},
			want:   "matched",
		},
		{
			name:   "verified barcode",
			record: model.AIORecord{Title: "Neon Horizon [FLAC]", MusicHints: model.MusicHints{Kind: "lossless", Barcode: "0123456789012"}},
			works:  []model.AIOWork{work},
			want:   "matched",
		},
		{
			name:   "verified catalog number with matching artist",
			record: model.AIORecord{Title: "Synthetic Duo - Neon Horizon [FLAC]", MusicHints: model.MusicHints{Kind: "lossless", CatalogNumber: "ORB 042"}},
			works:  []model.AIOWork{work},
			want:   "matched",
		},
		{
			name:   "catalog number contradicted by different artist",
			record: model.AIORecord{Title: "Other Band - Neon Horizon [FLAC]", MusicHints: model.MusicHints{Kind: "lossless", CatalogNumber: "ORB-042"}},
			works:  []model.AIOWork{work},
			want:   "unmatched",
		},
		{
			name:   "wrong artist rejected without strong ID",
			record: model.AIORecord{Title: "Different Artist - Neon Horizon (2024) [FLAC]", MusicHints: model.MusicHints{Categories: []int{3040}}},
			works:  []model.AIOWork{work},
			want:   "unmatched",
		},
		{
			name:   "missing artist without strong ID never guesses homonyms",
			record: model.AIORecord{Title: "Neon Horizon (2024) [FLAC]", MusicHints: model.MusicHints{Categories: []int{3040}}},
			works:  []model.AIOWork{work},
			want:   "unmatched",
		},
		{
			name:   "discography collection routed to review",
			record: model.AIORecord{Title: "Synthetic Duo - Complete Discography (2015-2024) [FLAC]", MusicHints: model.MusicHints{Categories: []int{3040}}},
			works:  []model.AIOWork{work},
			want:   "unmatched",
		},
		{
			name:   "homonymous albums by same artist flagged ambiguous",
			record: model.AIORecord{Title: "Synthetic Duo - Neon Horizon [FLAC]", MusicHints: model.MusicHints{Categories: []int{3040}}},
			works: []model.AIOWork{
				work,
				{ID: 11, Type: "music", MusicBrainz: "22222222-2222-3333-4444-555555555555", DisplayTitle: "Neon Horizon", Titles: []string{"Neon Horizon"}, Years: []int{2022}, Music: model.MusicInformation{PrimaryType: "EP", Artists: []string{"Synthetic Duo"}}},
			},
			want: "ambiguous",
		},
		{
			name:   "music information pending waits without guessing",
			record: model.AIORecord{Title: "Synthetic Duo - Neon Horizon (2024) [FLAC]", MusicInformationPending: true, MusicHints: model.MusicHints{Categories: []int{3040}}},
			works:  []model.AIOWork{work},
			want:   "unmatched",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed := ParseMusicRelease(tc.record)
			res, err := decideMusic(tc.record, parsed, func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
				if filter.Type != "music" {
					t.Fatalf("expected music filter type, got %q", filter.Type)
				}
				return tc.works, false, nil
			})
			if err != nil || res.Status != tc.want {
				t.Fatalf("status=%q want=%q reason=%q err=%v parsed=%+v", res.Status, tc.want, res.Reason, err, parsed)
			}
		})
	}
}

func TestMusicKeepsAudiobooksVideosAndAudioFileSelectionSeparate(t *testing.T) {
	// Audiobooks (3030) and videos must never be parsed as music.
	for _, rec := range []model.AIORecord{
		{Title: "Morgan Vale - The Amber Orchard [MP3 Audiobook]", MusicHints: model.MusicHints{Categories: []int{3030}}},
		{Title: "Example.Concert.2024.1080p.BluRay.x264.FLAC", VideoType: "movie"},
		{Title: "Synthetic.Odyssey.PC.ISO", GameHints: model.GameHints{Kind: "game"}},
	} {
		if parsed := ParseMusicRelease(rec); parsed.Kind != "" {
			t.Fatalf("non-music release parsed as music: %q -> %+v", rec.Title, parsed)
		}
	}

	// Music resource ID parsing & multi-track selection.
	res, err := release.ParseID("musicbrainz:11111111-2222-3333-4444-555555555555", "music")
	if err != nil || res.Kind != "musicbrainz" || res.ID != "11111111-2222-3333-4444-555555555555" || res.Type != "music" {
		t.Fatalf("ParseID music failed: %+v %v", res, err)
	}
	if _, err = release.ParseID("musicbrainz:11111111-2222-3333-4444-555555555555:1:2", "music"); err == nil {
		t.Fatal("music resource accepted episode numbering")
	}
	if _, err = release.ParseID("musicbrainz:not-a-uuid", "music"); err == nil {
		t.Fatal("music resource accepted invalid UUID")
	}

	singleTrack := []model.AIOFile{
		{Path: "01 - Opening.flac", Size: 40_000_000},
		{Path: "cover.jpg", Size: 200_000},
		{Path: "album.log", Size: 2_000},
	}
	chosen, ok := release.SelectFile(singleTrack, res)
	if !ok || chosen.Path != "01 - Opening.flac" {
		t.Fatalf("single audio track was not selected: %+v %v", chosen, ok)
	}
	multiTrack := append(singleTrack, model.AIOFile{Path: "02 - Horizon.flac", Size: 42_000_000})
	if _, ok = release.SelectFile(multiTrack, res); ok {
		t.Fatal("multi-track album silently chose one track instead of prompting")
	}
}

func TestJoinedMusicNamesRequireAUniqueFullCreditAlbumAndYear(t *testing.T) {
	album := func(id int64, credit, title string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "music", DisplayTitle: title, Titles: []string{title}, Years: []int{2024}, Music: model.MusicInformation{ArtistCredit: credit}}
	}
	work := album(1, "Synthetic Duo", "Neon Horizon")
	alias := album(2, "Synthetic Duo", "Another Album")
	alias.Titles = append(alias.Titles, "Neon Horizon")
	collab := album(3, "Synthetic Duo & Guest", "Neon Horizon")
	collab.Music.Artists = []string{"Synthetic Duo", "Guest"}
	wrongYear := work
	wrongYear.Years = []int{2023}
	const filename = "Synthetic.Duo.Neon.Horizon.2024.FLAC.[16bits.44.1kHz]-TAG"
	for _, tc := range []struct {
		name, title string
		works       []model.AIOWork
		overflow    bool
		want        string
	}{
		{"lossless", filename, []model.AIOWork{work}, false, "matched"},
		{"compressed", "Synthetic.Duo.Neon.Horizon.2024.WEB.MP3.320kbps-TAG", []model.AIOWork{work}, false, "matched"},
		{"wrong year", filename, []model.AIOWork{wrongYear}, false, "unmatched"},
		{"missing year", "Synthetic.Duo.Neon.Horizon.FLAC", []model.AIOWork{work}, false, "unmatched"},
		{"partial credit", filename, []model.AIOWork{collab}, false, "unmatched"},
		{"edition alias", filename, []model.AIOWork{alias}, false, "unmatched"},
		{"competing alias", filename, []model.AIOWork{alias, work}, false, "ambiguous"},
		{"other boundary", filename, []model.AIOWork{work, album(4, "Synthetic", "Duo Neon Horizon")}, false, "ambiguous"},
		{"unsplit title", filename, []model.AIOWork{album(5, "Other", "Synthetic Duo Neon Horizon"), work}, false, "ambiguous"},
		{"overflow", filename, []model.AIOWork{work}, true, "ambiguous"},
		{"volume", "Synthetic.Duo.Neon.Horizon.2.2024.FLAC", []model.AIOWork{work}, false, "unmatched"},
		{"unknown suffix", "Synthetic.Duo.Neon.Horizon.2024.FLAC.Bonus.Tracks", []model.AIOWork{work}, false, "unmatched"},
		{"two years", "Synthetic.Duo.Neon.Horizon.2023.2024.FLAC", []model.AIOWork{work}, false, "unmatched"},
		{"year in tag", "Synthetic.Duo.Neon.Horizon.2023.FLAC.16bit.44.1kHz-2024", []model.AIOWork{work}, false, "unmatched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{"media_type": "music"}
			r := model.AIORecord{Title: tc.title, MusicHints: model.MusicSourceHints(fields), BookHints: model.BookSourceHints(fields)}
			res, err := Decide(r, func(f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
				if f.Type != "music" || !f.ExactOnly || f.Year == nil || *f.Year != 2024 {
					t.Fatal(f)
				}
				return tc.works, tc.overflow, nil
			})
			if err != nil || res.Status != tc.want || (res.Work != nil) != (tc.want == "matched") {
				t.Fatalf("got %+v (%v)", res, err)
			}
			if res.Work != nil && (res.Work.ID != 1 || res.Record.Normalized != "neon horizon") {
				t.Fatal(res)
			}
		})
	}
}

func TestMusicCannotIgnoreNumbersOrTruncatedSearch(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		r := model.AIORecord{Title: "Synthetic Duo - The Extremely Long Neon Horizon Volume 2 (2024) [FLAC]", MusicHints: model.MusicHints{Kind: "music"}}
		work := model.AIOWork{ID: 1, Type: "music", DisplayTitle: "The Extremely Long Neon Horizon Volume 1", Music: model.MusicInformation{ArtistCredit: "Synthetic Duo"}, Years: []int{2024}}
		if overflow {
			work.DisplayTitle = "The Extremely Long Neon Horizon Volume 2"
		}
		res, err := Decide(r, func(f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
			if f.ExactOnly && !overflow {
				return nil, false, nil
			}
			return []model.AIOWork{work}, overflow, nil
		})
		if err != nil || res.Work != nil || overflow && res.Status != "ambiguous" {
			t.Fatal(res, err)
		}
	}
}

func TestMusicHomonymsAreToldApartByTheRelease(t *testing.T) {
	album := func(id int64, year int, kind string, tracks int, secondary ...string) model.AIOWork {
		return model.AIOWork{ID: id, Type: "music", DisplayTitle: "Neon Horizon", Titles: []string{"Neon Horizon"}, Years: []int{year}, Music: model.MusicInformation{ArtistCredit: "Synthetic Duo", PrimaryType: kind, SecondaryTypes: secondary, TrackCounts: []int{tracks}}}
	}
	for _, tc := range []struct {
		name, title string
		size        int64
		works       []model.AIOWork
		want        string
		id          int64
	}{
		{"year", "Synthetic Duo - Neon Horizon (2024) [FLAC]", 0, []model.AIOWork{album(1, 2010, "album", 12), album(2, 2024, "album", 12)}, "matched", 2},
		{"reissue", "Synthetic Duo - Neon Horizon (2024) [FLAC]", 0, []model.AIOWork{album(1, 2010, "album", 12)}, "matched", 1},
		{"other compilation", "Synthetic Duo - Neon Horizon (2024) [FLAC]", 0, []model.AIOWork{album(1, 2010, "album", 12, "compilation")}, "ambiguous", 0},
		{"same compilation", "Synthetic Duo - Neon Horizon (2010) [FLAC]", 0, []model.AIOWork{album(1, 2010, "album", 12, "compilation")}, "matched", 1},
		{"album or title song", "Synthetic Duo - Neon Horizon (2024) [FLAC]", 400_000_000, []model.AIOWork{album(1, 2024, "single", 2), album(2, 2024, "album", 12)}, "matched", 2},
		{"unknown size", "Synthetic Duo - Neon Horizon (2024) [FLAC]", 0, []model.AIOWork{album(1, 2024, "single", 2), album(2, 2024, "album", 12)}, "ambiguous", 0},
		{"declared type", "Synthetic Duo - Neon Horizon (Single) (2024) [FLAC]", 0, []model.AIOWork{album(1, 2024, "single", 2), album(2, 2024, "album", 12)}, "matched", 1},
		{"catalog duplicate", "Synthetic Duo - Neon Horizon (2024) [FLAC]", 0, []model.AIOWork{album(1, 2024, "album", 12), album(2, 2024, "album", 12)}, "matched", 1},
		{"live recording", "Synthetic Duo - Neon Horizon (Live 2024) [FLAC]", 0, []model.AIOWork{album(1, 2024, "album", 12)}, "unmatched", 0},
		{"joined name", "Synthetic.Duo.Neon.Horizon.2024.FLAC", 400_000_000, []model.AIOWork{album(1, 2024, "single", 2), album(2, 2024, "album", 12)}, "matched", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := model.AIORecord{Title: tc.title, Size: tc.size, MusicHints: model.MusicHints{Kind: "music"}}
			result, err := Decide(record, func(model.AIOCandidateFilter) ([]model.AIOWork, bool, error) { return tc.works, false, nil })
			if err != nil || result.Status != tc.want || result.Work != nil && result.Work.ID != tc.id {
				t.Fatal(result.Status, result.Reason, result.Work, err)
			}
		})
	}
}
