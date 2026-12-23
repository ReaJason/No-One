package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"noone/internal/buildinfo"
)

var ErrSignatureVerification = errors.New("update signature verification failed")

func SignedSumsMessage(version, rawSums string) []byte {
	ver := buildinfo.NormalizeVersion(version)
	return []byte("noone release " + ver + "\n" + rawSums)
}

func ParseChecksums(raw string) (map[string]string, error) {
	sums := make(map[string]string)
	for rawLine := range strings.SplitSeq(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("malformed checksum line: %q", line)
		}
		digest := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(digest) != 64 {
			return nil, fmt.Errorf("invalid sha256 digest length in checksum line: %q", line)
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return nil, fmt.Errorf("invalid sha256 hex digest in checksum line: %q", line)
		}
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			return nil, fmt.Errorf("invalid asset filename in checksum line: %q", name)
		}
		sums[name] = digest
	}
	if len(sums) == 0 {
		return nil, errors.New("checksum file contains no entries")
	}
	return sums, nil
}

func VerifySignedChecksums(version, rawSums, rawSig, pubBase64 string) (map[string]string, error) {
	pubBytes, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(pubBase64), ""))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid embedded public key", ErrSignatureVerification)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(rawSig), ""))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return nil, fmt.Errorf("%w: invalid signature encoding", ErrSignatureVerification)
	}
	msg := SignedSumsMessage(version, rawSums)
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), msg, sigBytes) {
		return nil, fmt.Errorf("%w: ed25519 signature mismatch for version %s", ErrSignatureVerification, buildinfo.NormalizeVersion(version))
	}
	return ParseChecksums(rawSums)
}
