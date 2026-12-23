package update

import (
	"os"
	"strings"
)

const (
	DefaultRepo    = "ReaJason/No-One"
	ChannelStable  = "stable"
	ChannelPreview = "preview"
)

// DefaultPublicKey is the base64-encoded 32-byte Ed25519 public key used to verify
// SHA256SUMS.txt.sig offline. Populate it with `just update-keygen` or via
// -ldflags "-X noone/internal/update.DefaultPublicKey=...".
var DefaultPublicKey = "3b3PRpAUmjuGS9amgXLvB7NwqGthRY58+eKDyL3WxYI="

func EffectivePublicKey() string {
	if envPub := strings.TrimSpace(os.Getenv("NOONE_UPDATE_PUBLIC_KEY")); envPub != "" {
		return envPub
	}
	return strings.TrimSpace(DefaultPublicKey)
}

func EffectiveRepo() string {
	if envRepo := strings.TrimSpace(os.Getenv("NOONE_UPDATE_REPO")); envRepo != "" {
		return envRepo
	}
	return DefaultRepo
}

func EffectiveFeedOverride() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("NOONE_UPDATE_FEED")), "/")
}
