package scheduling

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestOnlyAChangeOfTheSelectedRecordsStartsAnImportOver(t *testing.T) {
	base := func() model.Provider {
		return model.Provider{
			ID: "example", Name: "Example", Adapter: "json", Enabled: true, URL: "https://archive.example/catalog",
			Schedule:  model.Schedule{Every: "1m", Mode: model.ModeIncremental},
			Traversal: &model.JSONTraversal{EnrichFields: []string{"files"}, WindowPages: 5},
		}
	}
	for name, test := range map[string]struct {
		change func(*model.Provider)
		same   bool
	}{
		"nothing":        {func(*model.Provider) {}, true},
		"former adapter": {func(p *model.Provider) { p.Adapter = "http_json" }, true},
		"name":           {func(p *model.Provider) { p.Name = "Renamed" }, true},
		"pace":           {func(p *model.Provider) { p.RequestInterval, p.RequestTimeout = "5s", "71s" }, true},
		"quota":          {func(p *model.Provider) { p.RequestLimits = &model.RequestLimits{} }, true},
		"schedule":       {func(p *model.Provider) { p.Schedule = model.Schedule{Every: "2h", MaxPages: 50} }, true},
		"sync interval":  {func(p *model.Provider) { p.CatalogSync = &model.CatalogSync{IntervalMinutes: 30} }, true},
		"details": {func(p *model.Provider) {
			p.Traversal.EnrichFields, p.Traversal.MetadataAfterIncremental = nil, true
		}, true},
		"address":   {func(p *model.Provider) { p.URL = "https://different.example/catalog" }, false},
		"listings":  {func(p *model.Provider) { p.HTTP.ListingPaths = []string{"/another-listing"} }, false},
		"mapping":   {func(p *model.Provider) { p.Mapping.ID = "/different_id" }, false},
		"traversal": {func(p *model.Provider) { p.Traversal.WindowPages = 6 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			changed := base()
			test.change(&changed)
			if same := SameSelection(base(), changed); same != test.same {
				t.Fatalf("same selection = %t", same)
			}
		})
	}
}
