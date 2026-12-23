package model

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
)

const CatalogSnapshotExpiredCode = "catalog_snapshot_expired"
const CatalogSelectionMismatchCode = "catalog_selection_mismatch"

// CatalogProtocol is the newest envelope version this build reads. Receivers
// announce it, because version 5 shares identifiers that earlier ones refuse
// along with the whole page.
const CatalogProtocol = 5
const CatalogProtocolHeader = "X-AIOSources-Catalog-Protocol"

// CatalogOrigin preserves identity across imports without confusing it with the
// local source that owns an imported copy.
// Native source identifiers are opaque: raw GUIDs can contain tracker secrets.
type CatalogOrigin struct {
	InstanceID string `json:"instance_id"`
	ProviderID string `json:"provider_id"`
	SourceID   string `json:"source_id"`
}

const catalogIdentityDomain = "aiosources.catalog.identity.v2\x00"

func hashCatalogOrigin(domain string, origin CatalogOrigin) string {
	hash := sha256.New()
	_, _ = io.WriteString(hash, domain)
	var size [8]byte
	for _, value := range []string{origin.InstanceID, origin.ProviderID, origin.SourceID} {
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		_, _ = hash.Write(size[:])
		_, _ = io.WriteString(hash, value)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// CatalogItemID hashes a length-delimited UTF-8 identity tuple under the
// AIOSources identity domain. It is stable across repeated imports and does
// not depend on JSON escaping conventions.
func CatalogItemID(origin CatalogOrigin) string {
	return hashCatalogOrigin(catalogIdentityDomain, origin)
}

// MatchesCatalogItemID verifies that id matches the canonical AIOSources
// catalog identity for origin.
func MatchesCatalogItemID(id string, origin CatalogOrigin) bool {
	return id == CatalogItemID(origin)
}

type CatalogItem struct {
	ID      string         `json:"id"`
	Origin  CatalogOrigin  `json:"origin"`
	Deleted bool           `json:"deleted,omitempty"`
	Fields  map[string]any `json:"fields,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

// CatalogEnvelope is the versioned HTTP/JSON sharing protocol. A checkpoint is
// published only on the final page; next_cursor and checkpoint are exclusive.
type CatalogEnvelope struct {
	Entities   CatalogEntities   `json:"entities,omitzero"`
	Supplement CatalogSupplement `json:"supplement,omitzero"`
	Version    int               `json:"version"`
	InstanceID string            `json:"instance_id"`
	Mode       string            `json:"mode"`
	Items      []CatalogItem     `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
	Checkpoint string            `json:"checkpoint,omitempty"`
}

// CatalogCursor is immutable run continuation state, separate from the last
// successfully published cross-run checkpoint.
type CatalogCursor struct {
	Generation      uint64          `json:"generation,omitempty"` // Separates page fingerprints after a snapshot expires.
	Protocol        int             `json:"protocol,omitempty"`
	Entities        CatalogEntities `json:"entities,omitzero"`
	CacheGeneration int64           `json:"cache_generation,omitempty"`
	Version         int             `json:"catalog_version"`
	InstanceID      string          `json:"instance_id"`
	Mode            string          `json:"mode"`
	Cursor          string          `json:"cursor,omitempty"`
	Checkpoint      string          `json:"checkpoint,omitempty"`
	BaseCheckpoint  string          `json:"base_checkpoint,omitempty"`
	BaseEndpoint    string          `json:"base_endpoint,omitempty"`
	Done            bool            `json:"done,omitempty"`
}
