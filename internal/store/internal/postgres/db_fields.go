package postgres

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/theo-bnts/aiosources/internal/model"
)

func PageOptions(opts model.ListOptions) model.ListOptions {
	if opts.Limit <= 0 {
		opts.Limit = 50
	}
	if opts.Limit > 500 {
		opts.Limit = 500
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	if opts.Offset > 1000000 {
		opts.Offset = 1000000
	}
	return opts
}

func JSONObject(value map[string]any) ([]byte, error) {
	if value == nil {
		return []byte("{}"), nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, errors.New("cannot encode structured fields")
	}
	return encoded, nil
}

func DecodeObject(data []byte) (map[string]any, error) {
	value := make(map[string]any)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.New("stored structured fields are invalid")
	}
	if value == nil {
		value = make(map[string]any)
	}
	return value, nil
}
