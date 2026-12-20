package release

import (
	"encoding/json"
)

type SourceEpisode struct {
	Season  *int `json:"season"`
	Episode *int `json:"episode"`
}

func (s *SourceEpisode) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	for key, dst := range map[string]**int{"season": &s.Season, "episode": &s.Episode} {
		v := raw[key]
		if len(v) == 0 || string(v) == "null" {
			continue
		}
		var n int
		if json.Unmarshal(v, &n) != nil {
			n = -1
		}
		*dst = &n
	}
	return nil
}
