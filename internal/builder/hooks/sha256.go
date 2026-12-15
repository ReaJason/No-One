package hooks

import (
	"crypto/sha256"
	"encoding/hex"
)

func SHA256HexString(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}
