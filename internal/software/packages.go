package software

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

var packageVersionRE = regexp.MustCompile(`^winget:.*?\.v?(\d+(?:\.\d+)*)$`)
var nameVersionRE = regexp.MustCompile(`[^\p{L}\p{N}.](\d+(?:\.\d+)*)[^\p{L}\p{N}]*$`)

// PackageVersion is the version that a package is limited to. Registries publish
// one package per major or minor version of some products, all with one name.
// Vulnerability databases only quote an arbitrary version in their names.
func PackageVersion(w model.AIOWork) string {
	if match := packageVersionRE.FindStringSubmatch(w.SoftwareKey); match != nil {
		return match[1]
	}
	if match := nameVersionRE.FindStringSubmatch(w.DisplayTitle); match != nil && !strings.HasPrefix(w.SoftwareKey, "cpe:") {
		return match[1]
	}
	return ""
}

func compact(s string) string { return strings.ReplaceAll(Normalize(s), " ", "") }

// packageID names the vendor and product in the same way for every registry.
func packageID(key string) string {
	registry, id, _ := strings.Cut(key, ":")
	switch registry {
	case "winget":
		segments := strings.Split(id, ".")
		for i, segment := range segments {
			segments[i] = compact(segment)
		}
		return strings.Join(segments, ".")
	case "cpe":
		if part := strings.SplitN(id, ":", 3); len(part) == 3 {
			vendor, product := compact(part[1]), compact(part[2])
			if rest := strings.TrimPrefix(product, vendor); rest != "" {
				product = rest
			}
			return vendor + "." + product
		}
	}
	return "." + compact(id)
}

// ProductID is the product part of a registry key.
func ProductID(key string) string {
	return compact(key[max(strings.LastIndex(key, ":"), strings.Index(key, "."))+1:])
}

// SameProduct reports whether two registry entries describe one product, or
// one is an edition of the other.
func SameProduct(a, b model.AIOWork) bool {
	x, y := packageID(a.SoftwareKey)+".", packageID(b.SoftwareKey)+"."
	if strings.HasPrefix(x, y) || strings.HasPrefix(y, x) {
		return true
	}
	_, first, _ := strings.Cut(x, ".")
	_, second, _ := strings.Cut(y, ".")
	if strings.ReplaceAll(first, ".", "") != strings.ReplaceAll(second, ".", "") {
		return false
	}
	// "Example Systems, Inc." and "Examplesystems"
	x, y = compact(a.Software.Vendor), compact(b.Software.Vendor)
	return min(len(x), len(y)) > 3 && (strings.HasPrefix(x, y) || strings.HasPrefix(y, x))
}

// ComparePackages puts a product before its editions, and a package before the
// vulnerability database entry of the same product.
func ComparePackages(a, b string) int {
	x, y := packageID(a), packageID(b)
	return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y), cmp.Compare(b, a))
}

// IsMobile reports whether a release only runs on phones and tablets.
func IsMobile(platforms []string) bool {
	return len(platforms) > 0 && !slices.ContainsFunc(platforms, func(platform string) bool { return platform != "android" && platform != "ios" })
}
