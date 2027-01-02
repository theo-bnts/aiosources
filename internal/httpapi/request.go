package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

const defaultMaxJSONBodyBytes = 1 << 20

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	return decodeJSONWithLimit(w, r, destination, defaultMaxJSONBodyBytes)
}

func decodeJSONWithLimit(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) bool {
	data, ok := readJSON(w, r, maxBytes)
	return ok && decodeJSONFields(w, data, destination)
}

// decodeCompleteJSON reads settings that replace every saved value. A page opened
// before an update can omit an option, which must not change it without an error.
// A creation (POST) replaces nothing: omitted fields keep destination's defaults.
func decodeCompleteJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	return decodeCompleteJSONWithLimit(w, r, destination, defaultMaxJSONBodyBytes)
}

func decodeCompleteJSONWithLimit(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) bool {
	data, ok := readJSON(w, r, maxBytes)
	if !ok || !decodeJSONFields(w, data, destination) {
		return false
	}
	if r.Method != http.MethodPost && !completeJSON(data, destination) {
		writeError(w, http.StatusBadRequest, "Some settings are missing. Reload the page and try again.")
		return false
	}
	return true
}

// completeJSON reports whether data sets every field of decoded, at any depth.
// A null that left a value unchanged counts as missing, except for an option
// that compact JSON omits when it is not set: there, null says so.
func completeJSON(data []byte, decoded any) bool {
	encoded, err := json.Marshal(decoded)
	var sent, expected any
	if err != nil || json.Unmarshal(data, &sent) != nil || json.Unmarshal(encoded, &expected) != nil {
		return false
	}
	expectOmittedFields(expected, reflect.TypeOf(decoded))
	return coversJSON(sent, expected)
}

// expectOmittedFields adds the fields that the JSON of form left out. Only those
// tagged form:"optional" may be absent: they are not options of the saved form.
func expectOmittedFields(expected any, form reflect.Type) {
	switch form.Kind() {
	case reflect.Pointer:
		expectOmittedFields(expected, form.Elem())
	case reflect.Map:
		entries, _ := expected.(map[string]any)
		for _, entry := range entries {
			expectOmittedFields(entry, form.Elem())
		}
	case reflect.Slice:
		items, _ := expected.([]any)
		for _, item := range items {
			expectOmittedFields(item, form.Elem())
		}
	case reflect.Struct:
		fields, ok := expected.(map[string]any)
		if !ok {
			return
		}
		for field := range form.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if field.Anonymous && name == "" {
				expectOmittedFields(expected, field.Type)
			} else if value, written := fields[name]; written {
				expectOmittedFields(value, field.Type)
			} else if name != "-" && field.Tag.Get("form") != "optional" {
				fields[name] = nil
			}
		}
	}
}

func coversJSON(sent, expected any) bool {
	switch expected := expected.(type) {
	case nil:
		return true
	case map[string]any:
		fields, _ := sent.(map[string]any)
		for name, value := range expected {
			if got, ok := fields[name]; !ok || !coversJSON(got, value) {
				return false
			}
		}
	case []any:
		items, _ := sent.([]any)
		for i, value := range expected {
			if i >= len(items) || !coversJSON(items[i], value) {
				return false
			}
		}
	}
	return sent != nil
}

func readJSON(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "A JSON request is required")
		return nil, false
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxJSONBodyBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil || !utf8.Valid(data) {
		writeError(w, http.StatusBadRequest, "Invalid or oversized JSON body")
		return nil, false
	}
	// Validate the document before decoding into a command. encoding/json otherwise
	// accepts duplicate keys and null objects, which can silently change intent.
	if !uniqueJSONObject(data) {
		writeError(w, http.StatusBadRequest, "A single JSON object with unique field names is required")
		return nil, false
	}
	return data, true
}

func decodeJSONFields(w http.ResponseWriter, data []byte, destination any) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON fields or values")
		return false
	}
	return true
}

func uniqueJSONObject(data []byte) bool {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := uniqueJSONValue(decoder, 0); err != nil {
		return false
	}
	_, err := decoder.Token()
	return errors.Is(err, io.EOF)
}

func uniqueJSONValue(decoder *json.Decoder, depth int) error {
	if depth > 64 {
		return model.ErrInvalid
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]bool{}
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok || seen[key] {
				return model.ErrInvalid
			}
			seen[key] = true
			if err := uniqueJSONValue(decoder, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := uniqueJSONValue(decoder, depth+1); err != nil {
				return err
			}
		}
	default:
		return model.ErrInvalid
	}
	_, err = decoder.Token()
	return err
}

// Endpoints retain their page sizes, but share parsing and the same offset
// bound. Ambiguous duplicate parameters are rejected by requestQuery first.
func paginationOptions(w http.ResponseWriter, query url.Values, defaultLimit, maxLimit int) (model.ListOptions, bool) {
	options := model.ListOptions{Limit: defaultLimit}
	if raw := query.Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxLimit {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Limit must be between 1 and %d", maxLimit))
			return options, false
		}
		options.Limit = value
	}
	if raw := query.Get("offset"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > 1000000 {
			writeError(w, http.StatusBadRequest, "Offset must be between 0 and 1000000")
			return options, false
		}
		options.Offset = value
	}
	return options, true
}
