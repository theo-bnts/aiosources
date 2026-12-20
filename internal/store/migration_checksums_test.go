package store

import "testing"

// Fingerprints of the exact Go strings used before the SQL was moved to
// embedded files. Any edit would prevent existing installations from starting.
func TestEmbeddedMigrationChecksums(t *testing.T) {
	expected := map[int]string{
		112: "9751a4df5f97615553e4a433c020c724f14c6ee2359654e9321994b5f6aeef09",
		113: "d28b93a416ea23acab69da71f1c798a8a5d8c3d225834d90dd8ac941b0552f38",
		114: "385cb3cc3432423b88ffdefade688991789014a5e85bbba748ce108357eda47f",
		115: "d4be77f4b2092266b86707733d96b4aa7c2178160806afbe20908ac69d343fec",
		116: "4f6d10a42053da9885bd2afc303f52a9e5ab775a169329c7cbc30270d95c4cbb",
		117: "1262758c5da87b0c4f7f0d1e26e99c74c9ebbc34792b199ae5af514ec1b18676",
		118: "2e1e83c09c93f61f76c426951f27ed61e9d2e1506da8653430db27c65c780e39",
		119: "e40713b711ac930dfc54620d6577bd3801ad601ded69d79c2d9ab4d280e0710e",
		120: "7696d7a6932631eb43b81735c29b22604100ba4afdb046faaec4f62ecc036972",
		121: "9b62232b3a004d8d3213b0c44fbc6c821c7f214631b2cec559fec81097b73ff8",
		122: "c8b665cacf0047a9b3998bf39192266ad54fddfef39c21f0749194fe92b70551",
		123: "efb05de8cab08d50e34e5cbcbf576c393c6a4b08cbb498cd848fc43301a0130b",
		124: "ee08984e558dc412b936d06917ce71f7614c24046aa7e766c98f37dcca7995de",
		125: "90e3c0be0b98cd11bfd75441f37cc7af8a04f3079304cd3f6cc5493613d13795",
		126: "4eb9a94d58e423111a7b87082e3a7f5a8786eb21eb58a5ed1714cc04f5a2befc",
		127: "d9c28ac2cabd8234dfbd69d2fd6ca4e8b9780382a0f4d82cee652a65020826e1",
		128: "7a52157da4cafcc6255a4695511737ee72f38ab796804b0d1f24467a08f82536",
	}
	for _, m := range append([]migration{{minimumSchemaVersion, initialSchema}}, migrations...) {
		if want, ok := expected[m.version]; ok {
			if got := schemaChecksum(m.sql); got != want {
				t.Errorf("migration %d checksum changed: %s, expected %s", m.version, got, want)
			}
			delete(expected, m.version)
		}
	}
	for v := range expected {
		t.Errorf("missing migration %d", v)
	}
}
