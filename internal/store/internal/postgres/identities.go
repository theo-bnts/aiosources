package postgres

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

func NewID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", errors.New("cannot generate collection identity")
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	raw := hex.EncodeToString(value[:])
	return raw[:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:], nil
}

const providerLeaseDomain = "aiosources.provider.v1\x00"

func ProviderLockKey(providerID string) int64 {
	sum := sha256.Sum256([]byte(providerLeaseDomain + providerID))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}
