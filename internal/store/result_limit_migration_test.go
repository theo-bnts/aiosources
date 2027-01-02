package store

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestSingleResultLimitKeepsTheAppliedLimit(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 155); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ id, format, before, after string }{
		{"s-open", "stremio", `{"mode":"all","max_results":80,"max_cached":20}`, `{"mode":"all","max_results":80,"max_cached":20}`},
		{"s-cached", "stremio", `{"mode":"all","cached_only":true,"max_results":80,"max_cached":20}`, `{"mode":"all","cached_only":true,"max_results":20,"max_cached":20}`},
		{"s-unused", "stremio", `{"mode":"all","cached_only":true,"max_results":80}`, `{"mode":"all","cached_only":true}`},
		{"s-none", "stremio", `{"mode":"all","cached_only":true}`, `{"mode":"all","cached_only":true}`},
		{"t-open", "torznab", `{"max_results":80,"max_cached":20}`, `{"max_results":80}`},
		{"t-cached", "torznab", `{"cached_only":true,"max_results":80,"max_cached":20}`, `{"cached_only":true,"max_results":20}`},
		{"t-unused", "torznab", `{"cached_only":true,"max_results":80}`, `{"cached_only":true}`},
		{"t-plain", "torznab", `{"max_results":80}`, `{"max_results":80}`},
		{"t-none", "torznab", `{}`, `{}`},
	}
	for _, tc := range cases {
		if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.shares(id,name,scope,source_ids,fields,password_hash,format,`+map[string]string{"stremio": "stream", "torznab": "torznab"}[tc.format]+`_preferences)
VALUES($1,$1,'all','{}','{title}',decode(repeat('00',32),'hex'),$2,$3)`, tc.id, tc.format, tc.before); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.migrateThrough(ctx, 156); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		var encoded []byte
		var revision int
		if err := db.pool.QueryRow(ctx, `SELECT CASE format WHEN 'stremio' THEN stream_preferences ELSE torznab_preferences END,revision FROM aiosources.shares WHERE id=$1`, tc.id).Scan(&encoded, &revision); err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := json.Unmarshal(encoded, &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(tc.after), &want); err != nil {
			t.Fatal(err)
		}
		wantRevision := 1
		if tc.before != tc.after {
			wantRevision = 2
		}
		if !reflect.DeepEqual(got, want) || revision != wantRevision {
			t.Errorf("%s: got %s revision %d, want %s revision %d", tc.id, encoded, revision, tc.after, wantRevision)
		}
	}
}
