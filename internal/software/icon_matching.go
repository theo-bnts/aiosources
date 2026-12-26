package software

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// editionWordsRE matches the last words of a name that only tell its versions
// and editions apart, as in "Example Studio CC 2026".
var editionWordsRE = regexp.MustCompile(`(?: (?:v?\d+(?:v\d+)?|cc|dc|x))+$`)

// iconOwner is an application whose own icon also suits its other entries.
type iconOwner struct {
	key     string
	vendor  string
	sites   []string
	version string
	ref     string
}

// iconIndex finds the image of a product by package, then by name.
type iconIndex struct {
	caskflow map[string]string // by Homebrew Cask token
	winget   map[string]string // by lowercase PackageIdentifier
	wikidata map[string]string // by item name, "" when several images claim it
	aliases  map[string]string // by any name of an item, "" when several images claim it
	owners   map[string][]iconOwner
}

// matchIcons gives each product the icon of its exact package, else the one of
// the same application under another package, else the one of its Wikidata item.
// Only the image is shared: every product keeps its own identifiers.
func matchIcons(clusters []*mergeCluster, icons []IconEntry) map[*mergeCluster]string {
	index := &iconIndex{
		caskflow: map[string]string{}, winget: map[string]string{}, wikidata: map[string]string{}, aliases: map[string]string{},
		owners: map[string][]iconOwner{},
	}
	for _, icon := range icons {
		ref := ValidIconRef(icon.IconRef)
		if !strings.HasPrefix(ref, icon.Provider+":") {
			continue
		}
		switch icon.Provider {
		case IconProviderCaskFlow:
			index.caskflow[icon.ExternalID] = ref
		case IconProviderWinGet:
			index.winget[icon.ExternalID] = ref
		case IconProviderWikidata:
			claimName(index.wikidata, icon.Name, ref)
			for _, alias := range icon.Aliases {
				claimName(index.aliases, alias, ref)
			}
		}
	}

	refs := make(map[*mergeCluster]string, len(clusters))
	casks := make(map[string]struct{}, len(clusters))
	for _, c := range clusters {
		casks[c.homebrewCask] = struct{}{}
		if ref := index.exact(c); ref != "" {
			refs[c] = ref
			owner := iconOwner{key: c.canonicalKey(), vendor: c.vendorNorm, sites: c.siteNames(), version: c.latestVersion, ref: ref}
			for _, name := range c.iconNames() {
				index.owners[name] = append(index.owners[name], owner)
			}
		}
	}
	// Homebrew no longer publishes the casks it disabled, but their icons remain.
	for token, ref := range index.caskflow {
		if _, published := casks[token]; !published {
			name := Normalize(token)
			index.owners[name] = append(index.owners[name], iconOwner{key: token, ref: ref})
		}
	}
	for _, c := range clusters {
		if refs[c] == "" {
			if ref := index.byName(c); ref != "" {
				refs[c] = ref
			}
		}
	}
	return refs
}

// claimName drops a name that several images claim.
func claimName(names map[string]string, name, ref string) {
	name = Normalize(name)
	if other, claimed := names[name]; claimed && other != ref {
		ref = ""
	}
	names[name] = ref
}

// exact prefers CaskFlow (uniform 256x256 PNG) on the Homebrew Cask token, or on
// its base token for channel variants (e.g. "firefox@esr" -> "firefox"), then
// Microsoft WinGet on the PackageIdentifier.
func (x *iconIndex) exact(c *mergeCluster) string {
	base, _, _ := strings.Cut(c.homebrewCask, "@")
	return cmp.Or(x.caskflow[c.homebrewCask], x.caskflow[base], x.winget[strings.ToLower(c.wingetID)])
}

func (x *iconIndex) byName(c *mergeCluster) string {
	names := c.iconNames()
	for _, name := range names {
		var owners []iconOwner
		if full := c.fullName(name); full != "" {
			owners = slices.Clone(x.owners[full])
		}
		for _, owner := range x.owners[name] {
			if owner.madeBySame(c) {
				owners = append(owners, owner)
			}
		}
		if len(owners) > 0 {
			return slices.MaxFunc(owners, func(a, b iconOwner) int {
				return cmp.Or(CompareVersions(a.version, b.version), strings.Compare(b.key, a.key))
			}).ref
		}
	}
	for _, name := range names {
		if full := c.fullName(name); full != "" {
			if ref := cmp.Or(x.wikidata[full], x.aliases[full]); ref != "" {
				return ref
			}
		}
		if ref := x.wikidata[name]; ref != "" && c.namedAfterVendor(name) {
			return ref
		}
	}
	return ""
}

// iconNames lists the names of a product without its vendor, the exact ones
// before the ones without version and edition.
func (c *mergeCluster) iconNames() []string {
	exact := []string{ProductNorm(c.name, c.vendor), ProductNorm(c.productNorm, c.vendor)}
	names := make([]string, 0, 4)
	for _, name := range append(exact, editionWordsRE.ReplaceAllString(exact[0], ""), editionWordsRE.ReplaceAllString(exact[1], "")) {
		if len([]rune(name)) >= 3 && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// fullName includes the vendor, so that it names a single product. It is empty
// when the vendor is unknown.
func (c *mergeCluster) fullName(name string) string {
	brand, _, _ := strings.Cut(c.vendorNorm, " ")
	switch {
	case brand == "":
		return ""
	case strings.HasPrefix(name, brand+" "):
		return name
	}
	return c.vendorNorm + " " + name
}

func (c *mergeCluster) siteNames() []string {
	var names []string
	for _, key := range c.homepageKeys {
		if host, ok := strings.CutPrefix(key, "host:"); ok {
			names = append(names, strings.Split(host, ".")...)
		}
	}
	return names
}

// madeBySame compares vendors, or a vendor with the website of the other
// product: Homebrew Cask has no vendors.
func (o iconOwner) madeBySame(c *mergeCluster) bool {
	switch {
	case o.vendor == "" && c.vendorNorm == "":
		return false
	case o.vendor == "":
		return slices.Contains(o.sites, compact(c.vendorNorm))
	case c.vendorNorm == "":
		return slices.Contains(c.siteNames(), compact(o.vendor))
	}
	return strings.Contains(o.vendor, c.vendorNorm) || strings.Contains(c.vendorNorm, o.vendor)
}

// namedAfterVendor tells that a name alone identifies the product. Unrelated
// products share common words such as "Notes".
func (c *mergeCluster) namedAfterVendor(name string) bool {
	vendor, product := compact(c.vendorNorm), compact(name)
	return len(vendor) >= 3 && len(product) >= 4 && (strings.Contains(vendor, product) || strings.Contains(product, vendor))
}
