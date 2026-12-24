package model

import (
	"encoding/json"
	"testing"
)

func TestSourceTotalOnlyCountsAWholeTraversal(t *testing.T) {
	searches := map[string]any{"search_queries": []any{"first", "second"}}
	for name, test := range map[string]struct {
		options map[string]any
		cursor  string
		want    int64
	}{
		"not started":            {cursor: ``},
		"no total":               {cursor: `{"version":1,"offset":50}`},
		"listing":                {cursor: `{"version":1,"offset":50,"total":320}`, want: 320},
		"every scope":            {cursor: `{"totals":[300,20]}`, want: 320},
		"scope not read yet":     {cursor: `{"totals":[300,-1]}`},
		"combined categories":    {cursor: `{"scope":0,"scopes":[[2000,5000]],"total":320}`, want: 320},
		"one of several scopes":  {cursor: `{"scope":0,"scopes":[[2000],[5000]],"total":300}`},
		"one of several queries": {options: searches, cursor: `{"scope":0,"scopes":[[2000]],"total":300}`},
	} {
		t.Run(name, func(t *testing.T) {
			if got := SourceTotal(Provider{Options: test.options}, json.RawMessage(test.cursor)); got != test.want {
				t.Fatalf("total = %d, want %d", got, test.want)
			}
		})
	}
}
