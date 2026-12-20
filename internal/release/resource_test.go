package release

import (
	"testing"
)

func TestResourceIDs(t *testing.T) {
	for _, id := range []string{"tt1234567:1:2", "tmdb:55:0:2", "imdb:1234567", "mal:21:3"} {
		if _, err := ParseID(id, "series"); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, id := range []string{"tt0", "tmdb:0", "tt123:1", "mal:1:2:3", "tt1:999999999999:1", "../tt1", "kitsu:no"} {
		if _, err := ParseID(id, "series"); err == nil {
			t.Errorf("accepted %s", id)
		}
	}
}
