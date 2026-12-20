package sharing

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCatalogProjectionPreservesSafeValuesAndRejectsPrivateStructures(t *testing.T) {
	fields, err := projectCatalogFields([]byte(`{"title":"Unmodified title","size":9007199254740993,"seeders":null,"category":["a",2,false,null],"categories":[{"url":"private"}],"published_at":{"secret":"private"},"info_hash":"exact-hash","download_url":"private","raw_id":24,"magnet":"private"}`), append(CatalogFields(), "download_url", "raw_id", "magnet"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"title": "Unmodified title", "size": json.Number("9007199254740993"), "category": []any{"a", json.Number("2"), false, nil}, "info_hash": "exact-hash"}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("unsafe or modified projection: %#v", fields)
	}
}
