package builder

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"noone/internal/assets"
	"noone/internal/builder/hooks"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

const RedactedPSKPlaceholder = "<SITE_PSK_REDACTED>"

type Engine struct {
	connectorArtifact func(string) ([]byte, error)
}

func NewGenerator() Generator {
	return &Engine{connectorArtifact: assets.ConnectorArtifact}
}

func (e *Engine) ProfilesForRuntime(runtime string) []ScriptProfile {
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case "java":
		return []ScriptProfile{{ID: "jsp", Label: "JSP (noone.jsp)", Filename: "noone.jsp"}}
	case "php":
		return []ScriptProfile{
			{ID: "standalone", Label: "Single PHP Entry (noone.php)", Filename: "noone.php"},
			{ID: "prepend", Label: "Silent auto_prepend_file Hook (noone-prepend.php)", Filename: "noone-prepend.php"},
		}
	case "dotnet":
		return []ScriptProfile{
			{ID: "aspnet-core", Label: "ASP.NET Core Middleware (NoOneMiddleware.cs)", Filename: "NoOneMiddleware.cs"},
			{ID: "iis-ashx", Label: "IIS ASP.NET Handler (noone.ashx)", Filename: "noone.ashx"},
		}
	case "nodejs":
		return []ScriptProfile{
			{ID: "cjs", Label: "CommonJS Middleware (noone-middleware.js)", Filename: "noone-middleware.js"},
			{ID: "esm", Label: "ES Module Middleware (noone-middleware.mjs)", Filename: "noone-middleware.mjs"},
		}
	case "asp":
		return []ScriptProfile{{ID: "standalone", Label: "IIS Classic ASP JScript (noone.asp)", Filename: "noone.asp"}}
	default:
		return nil
	}
}

func (e *Engine) Build(req BuildRequest) (*BuildResult, error) {
	runtime := strings.ToLower(strings.TrimSpace(req.Runtime))
	profile := strings.ToLower(strings.TrimSpace(req.Profile))
	profiles := e.ProfilesForRuntime(runtime)
	if len(profiles) == 0 {
		return nil, fmt.Errorf("%w: unsupported runtime %q", hooks.ErrInvalidInput, req.Runtime)
	}
	if profile == "" {
		profile = profiles[0].ID
	}
	if !hasProfile(profiles, profile) {
		return nil, fmt.Errorf("%w: unsupported %s profile %q", hooks.ErrInvalidInput, runtime, req.Profile)
	}
	tp := traffic.DefaultTrafficProfile()
	if req.TrafficProfile != nil {
		tp = *req.TrafficProfile
	}
	withHash, err := tp.WithHash()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", hooks.ErrInvalidInput, err)
	}
	if withHash.Hash != traffic.DefaultTrafficProfile().Hash {
		if err := hooks.ValidateProfileForDeployment(runtime, profile, withHash); err != nil {
			return nil, err
		}
	}
	psk, siteBaseID, err := decodeIdentity(req.PSKHex, req.SiteBaseID)
	if err != nil {
		return nil, err
	}
	pskHex := hex.EncodeToString(psk)
	siteBaseIDHex := hex.EncodeToString(siteBaseID[:])
	keyTag := sha256.Sum256([]byte("noone-key-tag:" + pskHex))

	var (
		built           *hooks.BuildResult
		connectorSHA256 string
	)
	switch runtime {
	case "java":
		artifact, artErr := e.connectorArtifact(runtime)
		if artErr != nil {
			return nil, artErr
		}
		connectorSHA256 = hooks.SHA256HexString(string(artifact))
		built, err = hooks.GenerateJavaJSPWithTrafficProfile(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash)
	case "php":
		built = hooks.GeneratePHPWithTrafficProfile(pskHex, siteBaseIDHex, profile == "prepend", withHash)
	case "dotnet":
		if profile == "aspnet-core" {
			built = hooks.GenerateDotNetWithTrafficProfile(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash)
		} else {
			built = hooks.GenerateDotNetAshxWithTrafficProfile(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash)
		}
	case "nodejs":
		built = hooks.GenerateNodeWithTrafficProfile(pskHex, siteBaseIDHex, profile == "esm", withHash)
	case "asp":
		built = hooks.GenerateASPWithTrafficProfile(pskHex, siteBaseIDHex, withHash)
	}
	if err != nil {
		return nil, err
	}
	if built == nil {
		return nil, fmt.Errorf("%w: empty build result", hooks.ErrInvalidInput)
	}
	return &BuildResult{
		Runtime: built.Runtime, Profile: built.Profile, Filename: built.Filename,
		ContentType: built.ContentType, Content: built.Content,
		PreviewContent: RedactPreview(built.Content, pskHex),
		DeployGuide:    built.DeployGuide, RollbackGuide: built.RollbackGuide,
		SHA256: built.SHA256, ConnectorSHA256: connectorSHA256, SiteBaseIDHex: siteBaseIDHex,
		ConnectionPatch:   buildConnectionPatch(withHash),
		AvailableProfiles: profiles, TrafficProfile: &withHash,
		TrafficProfileID: withHash.ID, TrafficProfileHash: withHash.Hash,
	}, nil
}

func hasProfile(profiles []ScriptProfile, id string) bool {
	for _, profile := range profiles {
		if profile.ID == id {
			return true
		}
	}
	return false
}

func decodeIdentity(pskHex string, siteBaseID [envelope.SiteBaseIDSize]byte) ([]byte, [envelope.SiteBaseIDSize]byte, error) {
	psk, err := hex.DecodeString(strings.TrimSpace(pskHex))
	if err != nil || len(psk) != envelope.KeySize {
		return nil, siteBaseID, fmt.Errorf("%w: psk_hex must encode 32 bytes", hooks.ErrInvalidInput)
	}
	if siteBaseID == ([envelope.SiteBaseIDSize]byte{}) {
		siteBaseID, err = envelope.DefaultSiteBaseID(psk)
		if err != nil {
			return nil, siteBaseID, err
		}
	}
	return psk, siteBaseID, nil
}

func RedactPreview(content, pskHex string) string {
	pskHex = strings.ToLower(strings.TrimSpace(pskHex))
	content = strings.ReplaceAll(content, pskHex, RedactedPSKPlaceholder)
	return strings.ReplaceAll(content, strings.ToUpper(pskHex), RedactedPSKPlaceholder)
}
