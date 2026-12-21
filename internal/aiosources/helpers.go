package aiosources

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
)

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func fingerprint(s string) string { v := sha256.Sum256([]byte(s)); return hex.EncodeToString(v[:]) }

// drainAndClose discards up to 4 KiB of unread error response body before
// closing so HTTP/1.1 persistent connections can be reused cleanly.
func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4096))
	_ = body.Close()
}

var regexpIMDb = regexp.MustCompile(`^tt[0-9]+$`)

func (s *serviceRuntime) sealVaultJSON(purpose string, value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	defer clear(data)
	sealed, err := s.Vault.Seal(purpose, data)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *serviceRuntime) openVaultJSON(purpose, token string, out any) error {
	if len(token) < 32 || strings.Contains(token, "~") {
		return model.ErrInvalid
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return model.ErrInvalid
	}
	data, err := s.Vault.Open(purpose, sealed)
	if err != nil {
		return model.ErrInvalid
	}
	defer clear(data)
	if json.Unmarshal(data, out) != nil {
		return model.ErrInvalid
	}
	return nil
}
