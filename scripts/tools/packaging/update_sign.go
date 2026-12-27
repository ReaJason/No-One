package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"

	"noone/internal/buildinfo"
	"noone/internal/update"
)

func signedSumsMessage(version string, sums []byte) []byte {
	ver := buildinfo.NormalizeVersion(version)
	return append([]byte("noone release "+ver+"\n"), sums...)
}

func decodeEd25519PrivateKey(raw string) (ed25519.PrivateKey, error) {
	cleaned := strings.Join(strings.Fields(raw), "")
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("decode NOONE_UPDATE_SIGNING_KEY base64: %w", err)
	}
	switch len(decoded) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(decoded), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(decoded), nil
	default:
		return nil, fmt.Errorf("NOONE_UPDATE_SIGNING_KEY decoded to %d bytes, want %d (seed) or %d (private key)", len(decoded), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}

func decodeEd25519PublicKey(raw string) (ed25519.PublicKey, error) {
	cleaned := strings.Join(strings.Fields(raw), "")
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("decode public key base64: %w", err)
	}
	if len(decoded) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key decoded to %d bytes, want %d", len(decoded), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(decoded), nil
}

func resolveExpectedPublicKey(override string) (ed25519.PublicKey, string, error) {
	rawPub := strings.TrimSpace(override)
	if rawPub == "" {
		rawPub = strings.TrimSpace(update.DefaultPublicKey)
	}
	if rawPub == "" {
		return nil, "", fmt.Errorf("embedded internal/update.DefaultPublicKey is empty")
	}
	pub, err := decodeEd25519PublicKey(rawPub)
	if err != nil {
		return nil, "", err
	}
	return pub, base64.StdEncoding.EncodeToString(pub), nil
}

func loadAndValidateSigningKey(expectedPubOverride string) (ed25519.PrivateKey, ed25519.PublicKey, error) {
	expectedPub, expectedPubB64, err := resolveExpectedPublicKey(expectedPubOverride)
	if err != nil {
		return nil, nil, err
	}
	rawKey := strings.TrimSpace(os.Getenv("NOONE_UPDATE_SIGNING_KEY"))
	if rawKey == "" {
		return nil, nil, fmt.Errorf("NOONE_UPDATE_SIGNING_KEY environment variable is empty")
	}
	priv, err := decodeEd25519PrivateKey(rawKey)
	if err != nil {
		return nil, nil, err
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return nil, nil, fmt.Errorf("unexpected public key type %T", priv.Public())
	}
	if !pub.Equal(expectedPub) {
		return nil, nil, fmt.Errorf("NOONE_UPDATE_SIGNING_KEY public key %s does not match expected %s", base64.StdEncoding.EncodeToString(pub), expectedPubB64)
	}
	return priv, pub, nil
}

func runUpdateKeygen(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("update-keygen", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generate ed25519 keypair: %w", err)
	}
	fmt.Fprintf(stdout, "NOONE_UPDATE_PUBLIC_KEY=%s\n", base64.StdEncoding.EncodeToString(pub))
	fmt.Fprintf(stdout, "NOONE_UPDATE_SIGNING_KEY=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()))
	return nil
}

func runUpdateValidateKey(args []string, stderr io.Writer) error {
	fs := newFlagSet("update-validate-key", stderr)
	expectedPub := fs.String("expected-pub", "", "optional base64 public key override (defaults to internal/update.DefaultPublicKey)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	_, _, err := loadAndValidateSigningKey(*expectedPub)
	return err
}

func runUpdateSign(args []string, stderr io.Writer) error {
	fs := newFlagSet("update-sign", stderr)
	version := fs.String("version", "", "release version (without or with leading v)")
	sumsPath := fs.String("sums", "", "path to SHA256SUMS.txt")
	outPath := fs.String("out", "", "output signature file path")
	expectedPub := fs.String("expected-pub", "", "optional base64 public key override (defaults to internal/update.DefaultPublicKey)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if strings.TrimSpace(*version) == "" || *sumsPath == "" || *outPath == "" {
		return fmt.Errorf("update-sign requires -version, -sums, and -out")
	}
	priv, pub, err := loadAndValidateSigningKey(*expectedPub)
	if err != nil {
		return err
	}
	sumsBytes, err := os.ReadFile(*sumsPath)
	if err != nil {
		return fmt.Errorf("read sums file: %w", err)
	}
	msg := signedSumsMessage(*version, sumsBytes)
	sig := ed25519.Sign(priv, msg)
	if !ed25519.Verify(pub, msg, sig) {
		return fmt.Errorf("self-verification of generated signature failed")
	}
	sigOut := base64.StdEncoding.EncodeToString(sig) + "\n"
	if err := os.WriteFile(*outPath, []byte(sigOut), 0o644); err != nil {
		return fmt.Errorf("write signature file: %w", err)
	}
	return nil
}

func runUpdateVerify(args []string, stderr io.Writer) error {
	fs := newFlagSet("update-verify", stderr)
	version := fs.String("version", "", "release version (without or with leading v)")
	sumsPath := fs.String("sums", "", "path to SHA256SUMS.txt")
	sigPath := fs.String("sig", "", "path to SHA256SUMS.txt.sig")
	pubKey := fs.String("pub", "", "optional base64 Ed25519 public key override (defaults to internal/update.DefaultPublicKey)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if strings.TrimSpace(*version) == "" || *sumsPath == "" || *sigPath == "" {
		return fmt.Errorf("update-verify requires -version, -sums, and -sig")
	}
	pub, _, err := resolveExpectedPublicKey(*pubKey)
	if err != nil {
		return err
	}
	sumsBytes, err := os.ReadFile(*sumsPath)
	if err != nil {
		return fmt.Errorf("read sums file: %w", err)
	}
	sigRaw, err := os.ReadFile(*sigPath)
	if err != nil {
		return fmt.Errorf("read sig file: %w", err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(sigRaw)), ""))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("invalid base64 ed25519 signature")
	}
	if !ed25519.Verify(pub, signedSumsMessage(*version, sumsBytes), sig) {
		return fmt.Errorf("signature verification failed for version %s", buildinfo.NormalizeVersion(*version))
	}
	return nil
}

func runVersionPick(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := newFlagSet("version-pick", stderr)
	channel := fs.String("channel", "preview", "channel filter: stable or preview")
	allowEmpty := fs.Bool("allow-empty", false, "exit 0 with empty output when no tag matches")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ch := strings.ToLower(strings.TrimSpace(*channel))
	if ch != "stable" && ch != "preview" {
		return fmt.Errorf("unsupported channel %q (expected stable or preview)", *channel)
	}
	var candidates []string
	if fs.NArg() > 0 {
		candidates = append(candidates, fs.Args()...)
	} else {
		raw, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("read tags from stdin: %w", err)
		}
		candidates = strings.Fields(string(raw))
	}
	best := ""
	for _, rawTag := range candidates {
		tag := strings.TrimSpace(rawTag)
		if !buildinfo.IsReleased(tag) {
			continue
		}
		if ch == "stable" && buildinfo.IsPrerelease(tag) {
			continue
		}
		if best == "" || buildinfo.CompareVersions(tag, best) > 0 {
			best = tag
		}
	}
	if best == "" {
		if *allowEmpty {
			return nil
		}
		return fmt.Errorf("no matching release tag found for channel %q", ch)
	}
	fmt.Fprintln(stdout, best)
	return nil
}

func runCalVerValidate(args []string, stderr io.Writer) error {
	fs := newFlagSet("calver-validate", stderr)
	version := fs.String("version", "", "bare CalVer release version (YYYY.MM.MICRO[-PRERELEASE][+BUILD])")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var inputs []string
	if *version != "" {
		inputs = append(inputs, *version)
	}
	inputs = append(inputs, fs.Args()...)
	if len(inputs) == 0 {
		return fmt.Errorf("calver-validate requires -version or at least one version argument")
	}
	for _, v := range inputs {
		if err := buildinfo.ValidateCalVerRelease(v); err != nil {
			return err
		}
	}
	return nil
}
