package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestPublicCatalogShareKeepsOnlyPermittedData(t *testing.T) {
	mixed := model.CatalogEntities{Metadata: true, Files: true, Availability: true, AvailabilityServices: []string{"torbox"}}
	metadata := model.CatalogEntities{Torrents: model.CatalogTorrentsPtr(false), Metadata: true}
	withCache := metadata
	withCache.Availability, withCache.AvailabilityServices = true, mixed.AvailabilityServices
	policy := model.PublicCatalogPolicy{PublicCatalogOptions: model.PublicCatalogOptions{
		Sources: []string{"alpha"}, Fields: []string{"title"},
		CatalogEntities: model.CatalogEntities{Metadata: true, Files: true},
	}}
	for _, tc := range []struct {
		name     string
		fields   []string
		services []string
		want     model.CatalogEntities
	}{
		{"cache disabled", []string{"title"}, nil, policy.CatalogEntities},
		{"cache services no longer overlap", []string{"title"}, []string{"alldebrid"}, policy.CatalogEntities},
		{"published fields no longer overlap", []string{"size"}, []string{"torbox"}, withCache},
		{"only metadata remains", []string{"size"}, nil, metadata},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ceiling := policy
			ceiling.CatalogEntities.Availability = len(tc.services) > 0
			ceiling.CatalogEntities.AvailabilityServices = tc.services
			options := model.PublicCatalogOptions{Fields: tc.fields, CatalogEntities: mixed}
			share, err := ResolvePublicCatalogShare(ceiling, options)
			if err != nil || !share.CatalogEntities.Valid() || !share.CatalogEntities.Equal(tc.want) {
				t.Fatalf("unexpected remaining permissions: %+v, %v", share.CatalogEntities, err)
			}
			var fields []string
			if tc.want.IncludesTorrents() {
				fields = policy.Fields
			}
			if share.Scope != "selected" || !slices.Equal(share.SourceIDs, policy.Sources) || !slices.Equal(share.Fields, fields) {
				t.Fatalf("unexpected sources or fields: %v, %v", share.SourceIDs, share.Fields)
			}
		})
	}
	for _, options := range []model.PublicCatalogOptions{
		{Sources: []string{"beta"}, CatalogEntities: mixed},
		{Fields: []string{"size"}},
		{CatalogEntities: model.CatalogEntities{Torrents: model.CatalogTorrentsPtr(false), Availability: true, AvailabilityServices: []string{"torbox"}}},
	} {
		if _, err := ResolvePublicCatalogShare(policy, options); !errors.Is(err, ErrCatalogAuthentication) {
			t.Fatalf("empty intersection admitted: %v", err)
		}
	}
}

func TestPublicCatalogGatesScopesContinuationsAndNoVisitorRows(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
 ('alpha','https://source.example/item?apikey=private-native-key','{"title":"Example Alpha","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":100,"download_url":"https://source.example/private-download?passkey=never-export","magnet":"magnet:?tr=https://private.example/announce"}'),
 ('beta','two','{"title":"Example Beta","info_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","size":200}')`); err != nil {
		t.Fatal(err)
	}
	access, err := db.PublicAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	grant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration}
	if _, _, err = db.PublicCatalogPage(ctx, grant, CatalogPageRequest{}); !errors.Is(err, ErrCatalogAuthentication) {
		t.Fatal("disabled public export admitted", err)
	}
	access.Enabled = true
	access.CatalogEnabled = false
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	var tracked int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.catalog_journal`).Scan(&tracked); err != nil || tracked != 0 {
		t.Fatal("disabled catalog permission still tracked records", tracked, err)
	}
	access, _ = db.PublicAccess(ctx)
	access.CatalogEnabled = true
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = db.PublicAccess(ctx)
	grant.Generation, grant.CatalogGeneration = access.Generation, access.CatalogGeneration
	first, revision, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Limit: 1})
	if err != nil || len(first.Items) != 1 || first.NextCursor == "" || first.Checkpoint != "" {
		t.Fatal("initial public page", err)
	}
	second, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Limit: 1, Cursor: first.NextCursor})
	if err != nil || len(second.Items) != 1 || second.Checkpoint == "" || second.Items[0].ID == first.Items[0].ID {
		t.Fatal("public continuation lost or duplicated a record", err)
	}
	raw, _ := json.Marshal([]model.CatalogEnvelope{first, second})
	for _, sensitive := range []string{"private-native-key", "private-download", "passkey", "magnet:", "private.example"} {
		if strings.Contains(string(raw), sensitive) {
			t.Fatal("public export disclosed sensitive input")
		}
	}
	var saved int
	if err = db.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.shares)+(SELECT count(*) FROM aiosources.share_requests)`).Scan(&saved); err != nil || saved != 0 {
		t.Fatal("visitor profiles were stored", saved, err)
	}
	if err = db.ValidatePublicCatalog(ctx, grant, revision); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.torrents SET fields=jsonb_set(fields,'{title}','"Example Alpha Updated"') WHERE provider_id='alpha'`); err != nil {
		t.Fatal(err)
	}
	delta, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Checkpoint: second.Checkpoint})
	if err != nil || delta.Mode != "incremental" || len(delta.Items) != 1 || delta.Items[0].Fields["title"] != "Example Alpha Updated" {
		t.Fatal("public delta", err)
	}
	policy, _ := db.PublicCatalogPolicy(ctx)
	policy.Sources = []string{"beta"}
	policy.Fields = []string{"title"}
	policy.CatalogEntities = model.CatalogEntities{}
	if err = db.SetPublicCatalogPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if err = db.ValidatePublicCatalog(ctx, grant, revision); !errors.Is(err, ErrCatalogAuthentication) {
		t.Fatal("old encoded response outlived a permission change", err)
	}
	refreshed, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Checkpoint: delta.Checkpoint})
	if err != nil || refreshed.Mode != "full" || len(refreshed.Items) != 1 || refreshed.Items[0].Origin.ProviderID != "beta" || len(refreshed.Items[0].Fields) != 1 {
		t.Fatal("changed ceiling did not require an authoritative restricted full", err)
	}
	restricted := grant
	restricted.Sources = []string{"alpha"}
	if _, _, err = db.PublicCatalogPage(ctx, restricted, CatalogPageRequest{}); !errors.Is(err, ErrCatalogAuthentication) {
		t.Fatal("an empty intersection broadened access", err)
	}
	access, _ = db.PublicAccess(ctx)
	access.CatalogEnabled = false
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.PublicCatalogPage(ctx, grant, CatalogPageRequest{}); !errors.Is(err, ErrCatalogAuthentication) {
		t.Fatal("withdrawing catalog permission did not revoke", err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.catalog_journal`).Scan(&tracked); err != nil || tracked != 0 {
		t.Fatal("inactive public sharing retained snapshots", tracked, err)
	}
	access, _ = db.PublicAccess(ctx)
	access.CatalogEnabled = true
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.PublicCatalogPage(ctx, grant, CatalogPageRequest{}); !errors.Is(err, ErrCatalogAuthentication) {
		t.Fatal("re-enabling restored a revoked link", err)
	}
}

func TestPublicSharingDataUsesExistingSafeProjectionsAndSeedsMetadata(t *testing.T) {
	ctx, db := sharingDatabase(t)
	fixture := catalogEntityFixture(t, ctx, db)
	if err := db.Sharing.DeleteShare(ctx, fixture.Share.ID, fixture.Share.Revision); err != nil {
		t.Fatal(err)
	}
	// No named recipient remains to keep the metadata change index alive.
	access, _ := db.PublicAccess(ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = db.PublicAccess(ctx)
	all := model.CatalogEntities{Metadata: true, Availability: true, Identifiers: true, Languages: true, Technical: true, Files: true}
	grant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration, PublicCatalogOptions: model.PublicCatalogOptions{CatalogEntities: all}}
	request := CatalogPageRequest{Limit: 1, Entities: all}
	var metadata, availability, items int
	var pages []model.CatalogEnvelope
	for range 20 {
		page, _, err := db.PublicCatalogPage(ctx, grant, request)
		if err != nil {
			t.Fatal(err)
		}
		if page.Version != 3 || !page.Entities.Equal(all) || !page.Supplement.Valid(all, page.Version, time.Now()) {
			t.Fatal("public supplement contract changed")
		}
		metadata += len(page.Supplement.Metadata)
		pages = append(pages, page)
		availability += len(page.Supplement.Availability)
		items += len(page.Items)
		body, _ := json.Marshal(page)
		for _, secret := range []string{"must-not-travel", "private.example/download", "\"id\":555", "\"link\""} {
			if strings.Contains(string(body), secret) {
				t.Fatal("private provider data exported")
			}
		}
		if page.Checkpoint != "" {
			break
		}
		if page.NextCursor == "" {
			t.Fatal("public supplement lost continuation")
		}
		request.Cursor = page.NextCursor
	}
	if metadata != 1 || availability != 1 || items != 2 {
		t.Fatal("public export lost existing metadata or cache observations", metadata, availability, items)
	}
	if pages[len(pages)-1].Checkpoint == "" {
		t.Fatal("public traversal did not complete")
	}
	// The ordinary remote-import path consumes public envelopes unchanged and
	// publishes their optional data only after the complete import succeeds.
	receiverContext, receiver := sharingDatabase(t)
	for _, id := range []string{"public-copy", "other-copy"} {
		provider := mirrorSource(id)
		provider.CatalogEntities = all
		run := mirrorClaim(t, receiverContext, receiver, provider, model.ModeFull)
		for _, page := range pages {
			run = applyCatalogEntityPage(t, receiverContext, receiver, run, page)
		}
		mirrorFinish(t, receiverContext, receiver, run, model.StatusSucceeded)
		if works, cache := catalogEntityCounts(t, receiverContext, receiver); works != 1 || cache != 1 {
			t.Fatal("public import lost or duplicated supplemental data", works, cache)
		}
	}
	reexport, err := receiver.Sharing.CreateShare(receiverContext, model.ShareInput{Name: "Receiver catalog", Enabled: true, Scope: "all", Fields: CatalogFields()})
	if err != nil {
		t.Fatal(err)
	}
	copyPage, err := receiver.CatalogPage(receiverContext, reexport.Share.ID, reexport.Password, CatalogPageRequest{})
	if err != nil || len(copyPage.Items) != 2 {
		t.Fatal("public copies lost their canonical origins", err)
	}
	// Receiver cannot request data the visitor left out of the issued capability.
	grant.CatalogEntities = model.CatalogEntities{}
	page, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Entities: all})
	if err != nil || !page.Entities.Empty() || !page.Supplement.Valid(model.CatalogEntities{}, page.Version, time.Now()) {
		t.Fatal("receiver widened the issued capability", err)
	}
	// Reuse a service-specific link and its checkpoint after cache access is withdrawn.
	grant.CatalogEntities = model.CatalogEntities{
		Torrents: model.CatalogTorrentsPtr(false), Metadata: true,
		Availability: true, AvailabilityServices: []string{"torbox"},
	}
	page, _, err = db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Entities: all})
	if err != nil || page.NextCursor == "" || len(page.Supplement.Metadata) != 1 {
		t.Fatal("expected metadata before the cache page", err)
	}
	page, _, err = db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Entities: all, Cursor: page.NextCursor})
	if err != nil || page.Checkpoint == "" || len(page.Supplement.Availability) != 1 {
		t.Fatal("expected a final cache page with a checkpoint", err)
	}
	policy, err := db.PublicCatalogPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	policy.CatalogEntities.Availability = false
	if err = db.SetPublicCatalogPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	page, _, err = db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Entities: all, Checkpoint: page.Checkpoint})
	if err != nil || page.Mode != "full" || page.Checkpoint == "" || !page.Entities.Metadata || page.Entities.Availability || len(page.Items) != 0 ||
		len(page.Supplement.Metadata) != 1 || len(page.Supplement.Availability) != 0 {
		t.Fatal("limited link did not refresh with only its remaining metadata", err)
	}
}

func TestPublicSharingResetRequiresAuthoritativeFullWithoutRevivingOldRows(t *testing.T) {
	ctx, db := sharingDatabase(t)
	access, _ := db.PublicAccess(ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "example", "one", `{"title":"Example release"}`, nil)
	access, _ = db.PublicAccess(ctx)
	grant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration}
	before, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{})
	if err != nil || len(before.Items) != 1 || before.Checkpoint == "" {
		t.Fatal("initial export", err)
	}
	settings, err := db.StorageOverview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.ResetSourceData(ctx, settings.Settings.Revision); err != nil {
		t.Fatal(err)
	}
	after, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Checkpoint: before.Checkpoint})
	if err != nil || after.Mode != "full" || len(after.Items) != 0 || after.Checkpoint == "" {
		t.Fatal("reset retained old public rows", err)
	}
}

func TestPublicSharingSelectedSourceDeletionNeverBecomesAllSources(t *testing.T) {
	ctx, db := sharingDatabase(t)
	policy, _ := db.PublicCatalogPolicy(ctx)
	policy.Sources = []string{"removed"}
	if err := db.SetPublicCatalogPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	access, _ := db.PublicAccess(ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = db.PublicAccess(ctx)
	grant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration}
	if err := db.DeleteSourceData(ctx, "removed", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{}); !errors.Is(err, ErrCatalogAuthentication) {
		t.Fatal("removed last allowed source widened export", err)
	}
	current, _ := db.PublicAccess(ctx)
	if current.CatalogEnabled || !current.Enabled {
		t.Fatal("source deletion did not revoke only catalog access")
	}
	if err := db.SetPublicAccess(ctx, access); !errors.Is(err, model.ErrConflict) {
		t.Fatal("an old settings form restored unrestricted catalog sharing", err)
	}
}

func TestPublicSharingByteBudgetKeepsAllContinuationRows(t *testing.T) {
	ctx, db := sharingDatabase(t)
	access, _ := db.PublicAccess(ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two", "three", "four"} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('example',$1,jsonb_build_object('title',$2::text))`, id, strings.Repeat("A", 2<<20)); err != nil {
			t.Fatal(err)
		}
	}
	access, _ = db.PublicAccess(ctx)
	grant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration}
	request := CatalogPageRequest{Limit: 1000}
	seen := map[string]bool{}
	pages := 0
	for range 5 {
		page, _, err := db.PublicCatalogPage(ctx, grant, request)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		body, _ := json.Marshal(page)
		if len(body) > 7<<20 {
			t.Fatal("public page exceeded its byte budget")
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatal("byte boundary duplicated a row")
			}
			seen[item.ID] = true
		}
		if page.Checkpoint != "" {
			break
		}
		request.Cursor = page.NextCursor
	}
	if pages != 2 || len(seen) != 4 {
		t.Fatal("byte boundary lost rows", pages, len(seen))
	}
}

func TestPublicCatalogOriginsMatchNamedCatalogs(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('alpha','one','{"title":"Example release","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')`); err != nil {
		t.Fatal(err)
	}
	access, _ := db.PublicAccess(ctx)
	access.Enabled = true
	access.CatalogEnabled = true
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = db.PublicAccess(ctx)
	public, _, err := db.PublicCatalogPage(ctx, model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration}, CatalogPageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	named, err := db.Sharing.CreateShare(ctx, model.ShareInput{Name: "Named catalog", Enabled: true, Scope: "all", Fields: CatalogFields()})
	if err != nil {
		t.Fatal(err)
	}
	private, err := db.CatalogPage(ctx, named.Share.ID, named.Password, CatalogPageRequest{})
	if err != nil || len(public.Items) != 1 || len(private.Items) != 1 || public.Items[0].ID != private.Items[0].ID || public.Items[0].Origin != private.Items[0].Origin {
		t.Fatal("public and named shares created different identities", err)
	}
	access, _ = db.PublicAccess(ctx)
	access.CatalogEnabled = false
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	private, err = db.CatalogPage(ctx, named.Share.ID, named.Password, CatalogPageRequest{})
	if err != nil || len(private.Items) != 1 {
		t.Fatal("disabling public sharing cleared a named catalog", err)
	}
}

func TestPublicCatalogNarrowingCannotExpandCacheScope(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"Example Alpha","info_hash":"`+catalogTestHash+`"}`, nil)
	for _, hash := range []string{catalogTestHash, strings.Repeat("f", 40)} {
		if err := db.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{
			Generation: 1, Hash: hash, Cached: true, CheckedAt: time.Now(), Files: []model.AIOFile{{Path: "Example.txt", Size: 100}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	access, _ := db.PublicAccess(ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = db.PublicAccess(ctx)
	policy, _ := db.PublicCatalogPolicy(ctx)
	policy.Fields = []string{"title"}
	policy.CatalogEntities = model.CatalogEntities{Availability: true}
	if err := db.SetPublicCatalogPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	cacheOnly := model.CatalogEntities{Torrents: model.CatalogTorrentsPtr(false), Availability: true}
	for _, tc := range []struct {
		name    string
		options model.PublicCatalogOptions
		request model.CatalogEntities
	}{
		{"receiver omits torrents", model.PublicCatalogOptions{CatalogEntities: policy.CatalogEntities}, cacheOnly},
		{"visitor omits torrents", model.PublicCatalogOptions{CatalogEntities: cacheOnly}, policy.CatalogEntities},
		{"fields no longer overlap", model.PublicCatalogOptions{CatalogEntities: policy.CatalogEntities, Fields: []string{"size"}}, policy.CatalogEntities},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration, PublicCatalogOptions: tc.options}
			page, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Entities: tc.request})
			if err != nil || !page.Entities.Equal(cacheOnly) || len(page.Items) != 0 || len(page.Supplement.Availability) != 1 || page.Supplement.Availability[0].Hash != catalogTestHash {
				t.Fatalf("expected only the catalog hash, got %d observations: %v", len(page.Supplement.Availability), err)
			}
		})
	}
}

func TestPublicAndTrustedCatalogPoliciesAreIndependentAndCacheOnlySkipsJournal(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"Example Alpha","info_hash":"`+catalogTestHash+`"}`, nil)
	if err := db.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{
		Generation: 1, Hash: catalogTestHash, Cached: true, CheckedAt: time.Now(), Files: []model.AIOFile{{Path: "Alpha.mkv", Size: 100}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Availability.SaveSharedAvailability(ctx, "alldebrid", model.AIOAvailability{
		Generation: 1, Hash: catalogTestHash, Cached: true, CheckedAt: time.Now(), Files: []model.AIOFile{{Path: "Alpha.mkv", Size: 100}},
	}); err != nil {
		t.Fatal(err)
	}
	cacheOnly := model.CatalogEntities{Torrents: model.CatalogTorrentsPtr(false), Availability: true, AvailabilityServices: []string{"torbox"}}
	pubPolicy, err := db.PublicCatalogPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pubPolicy.Fields = nil
	pubPolicy.CatalogEntities = cacheOnly
	if err = db.SetPublicCatalogPolicy(ctx, pubPolicy); err != nil {
		t.Fatal(err)
	}
	trustedPolicy, err := db.TrustedCatalogPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	trustedPolicy.Sources = []string{"alpha"}
	trustedPolicy.Fields = []string{"title"}
	trustedPolicy.CatalogEntities = model.CatalogEntities{Metadata: true}
	if err = db.SetTrustedCatalogPolicy(ctx, trustedPolicy); err != nil {
		t.Fatal(err)
	}
	access, _ := db.PublicAccess(ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	var tracked bool
	if err = db.pool.QueryRow(ctx, `SELECT enabled FROM aiosources.catalog_tracking WHERE singleton`).Scan(&tracked); err != nil || tracked {
		t.Fatal("cache-only public policy should not track torrent journal", tracked, err)
	}
	access, _ = db.PublicAccess(ctx)
	pubGrant := model.PublicCatalogGrant{Generation: access.Generation, CatalogGeneration: access.CatalogGeneration, PublicCatalogOptions: model.PublicCatalogOptions{CatalogEntities: cacheOnly}}
	pubPage, _, err := db.PublicCatalogPage(ctx, pubGrant, CatalogPageRequest{Entities: cacheOnly})
	if err != nil || pubPage.Version != 4 || len(pubPage.Items) != 0 || len(pubPage.Supplement.Availability) != 1 || pubPage.Supplement.Availability[0].Service != "torbox" {
		t.Fatalf("public cache-only export failed: %+v %v", pubPage, err)
	}
	// Enable a trusted user and verify they use trusted_catalog_policy independently.
	user, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "trusted@mail.example", Enabled: true, TrustedPermissions: model.TrustedPermissions{CatalogEnabled: true}}, "synthetic-hash")
	if err != nil {
		t.Fatal(err)
	}
	trustedGrant := model.PublicCatalogGrant{Trusted: &model.TrustedGrant{UserID: user.ID, Generation: user.Generation}, PublicCatalogOptions: model.PublicCatalogOptions{Fields: []string{"title"}}}
	trustedPage, _, err := db.PublicCatalogPage(ctx, trustedGrant, CatalogPageRequest{})
	if err != nil || len(trustedPage.Items) != 1 || trustedPage.Items[0].Fields["title"] != "Example Alpha" {
		t.Fatalf("trusted catalog export did not use trusted policy: %+v %v", trustedPage, err)
	}
	// Deleting the last explicitly selected source in trusted_catalog_policy revokes trusted catalog access without widening.
	if err = db.DeleteSourceData(ctx, "alpha", nil); err != nil {
		t.Fatal(err)
	}
	updatedUser, err := db.TrustedUser(ctx, model.TrustedGrant{UserID: user.ID, Generation: user.Generation + 1})
	if err != nil || updatedUser.CatalogEnabled {
		t.Fatalf("deleting last trusted catalog source did not revoke trusted catalog access: %+v %v", updatedUser, err)
	}
	updatedPub, _ := db.PublicAccess(ctx)
	if !updatedPub.CatalogEnabled {
		t.Fatal("deleting trusted policy source unexpectedly revoked public catalog access")
	}
}
