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
	"noone/internal/dotnetgen"
)

type Engine struct {
	connectorArtifact         func(string) ([]byte, error)
	connectorArtifactForFlags func(string, uint32) ([]byte, error)
}

func NewGenerator() Generator {
	return &Engine{
		connectorArtifact:         assets.ConnectorArtifact,
		connectorArtifactForFlags: assets.ConnectorArtifactForRuntimeFlags,
	}
}

func (e *Engine) ProfilesForRuntime(runtime string) []ScriptProfile {
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case "java":
		return []ScriptProfile{
			{ID: "jsp", Label: "JSP (noone.jsp)", Filename: "noone.jsp"},
			{ID: "jspx", Label: "JSPX (noone.jspx)", Filename: "noone.jspx"},
		}
	case "php":
		return []ScriptProfile{
			{ID: "standalone", Label: "Single PHP Entry (noone.php)", Filename: "noone.php"},
			{ID: "prepend", Label: "Silent auto_prepend_file Hook (noone-prepend.php)", Filename: "noone-prepend.php"},
		}
	case "dotnet":
		return []ScriptProfile{
			{ID: "iis-aspx", Label: "IIS ASP.NET Web Forms Page (noone.aspx)", Filename: "noone.aspx"},
			{ID: "aspnet-core", Label: "ASP.NET Core Middleware (NoOneMiddleware.cs)", Filename: "NoOneMiddleware.cs"},
			{ID: "iis-ashx", Label: "IIS ASP.NET Handler (noone.ashx)", Filename: "noone.ashx"},
			{ID: "iis-asmx", Label: "IIS ASP.NET SOAP Service (noone.asmx)", Filename: "noone.asmx"},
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
	advancedDotNet := false
	var normalizedDotNet dotnetgen.Options
	if runtime == "dotnet" && req.DotNetOptions != nil {
		norm, err := dotnetgen.NormalizeOptions(req.DotNetOptions)
		if err != nil {
			return nil, err
		}
		normalizedDotNet = norm
		advancedDotNet = normalizedDotNet.Mode == dotnetgen.ModeAdvanced
	}
	if profile == "" {
		profile = profiles[0].ID
	}
	if !advancedDotNet && !hasProfile(profiles, profile) {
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
	if !advancedDotNet {
		if profile == "iis-asmx" || withHash.Hash != traffic.DefaultTrafficProfile().Hash {
			if err := hooks.ValidateProfileForDeployment(runtime, profile, withHash); err != nil {
				return nil, err
			}
		}
	} else if withHash.Hash != traffic.DefaultTrafficProfile().Hash {
		validationProfile := "iis-ashx"
		if isPipelineInterceptDotNetComponent(normalizedDotNet.Component) {
			validationProfile = "aspnet-core"
		}
		if err := hooks.ValidateProfileForDeployment("dotnet", validationProfile, withHash); err != nil {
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
		built                *hooks.BuildResult
		connectorSHA256      string
		targetTier           string
		preferredCipherSuite uint8
	)
	switch runtime {
	case "java":
		artifact, artErr := e.connectorArtifact(runtime)
		if artErr != nil {
			return nil, artErr
		}
		connectorSHA256 = hooks.SHA256HexString(string(artifact))
		targetTier = "java5_baseline"
		preferredCipherSuite = uint8(envelope.SuiteAES128CTRHMACSHA256)
		switch profile {
		case "jsp":
			built, err = hooks.GenerateJavaJSPWithTrafficProfile(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash)
		case "jspx":
			built, err = hooks.GenerateJavaJSPXWithTrafficProfile(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash)
		}
	case "php":
		artifact, artErr := e.connectorArtifact(runtime)
		if artErr != nil {
			return nil, artErr
		}
		connectorSHA256 = hooks.SHA256HexString(string(artifact))
		targetTier = "php_openssl"
		preferredCipherSuite = uint8(envelope.SuiteAES128GCM)
		built = hooks.GeneratePHPWithConnTag(pskHex, siteBaseIDHex, connectorSHA256[:12], profile == "prepend", withHash)
	case "dotnet":
		if advancedDotNet {
			advancedResult, genErr := dotnetgen.Generate(dotnetgen.GenerateRequest{
				PSKHex:         pskHex,
				KeyTag:         hex.EncodeToString(keyTag[:6]),
				SiteBaseIDHex:  siteBaseIDHex,
				TrafficProfile: withHash,
				Options:        req.DotNetOptions,
			})
			if genErr != nil {
				return nil, genErr
			}
			targetTier = advancedResult.TargetTier
			preferredCipherSuite = advancedResult.PreferredCipherSuite
			connectorSHA256, err = e.dotnetConnectorSHA256(normalizedDotNet.TargetVersion)
			if err != nil {
				return nil, err
			}
			built = advancedDotNetHooksResult(advancedResult)
			break
		}
		resolvedVer, verErr := hooks.ResolveDotNetTargetVersion(profile, req.DotNetOptions)
		if verErr != nil {
			return nil, verErr
		}
		targetTier, preferredCipherSuite = hooks.DotNetTargetTier(resolvedVer)
		dotnetOpts := &hooks.DotNetOptions{TargetVersion: resolvedVer}
		switch profile {
		case "aspnet-core":
			built, err = hooks.GenerateDotNetWithOptions(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash, dotnetOpts)
		case "iis-ashx":
			built, err = hooks.GenerateDotNetAshxWithOptions(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash, dotnetOpts)
		case "iis-aspx":
			built, err = hooks.GenerateDotNetAspxWithOptions(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash, dotnetOpts)
		case "iis-asmx":
			built, err = hooks.GenerateDotNetAsmxWithOptions(pskHex, hex.EncodeToString(keyTag[:6]), siteBaseIDHex, withHash, dotnetOpts)
		}
	case "nodejs":
		targetTier = "node_modern"
		preferredCipherSuite = uint8(envelope.SuiteAES128GCM)
		built = hooks.GenerateNodeWithTrafficProfile(pskHex, siteBaseIDHex, profile == "esm", withHash)
	case "asp":
		artifact, artErr := e.connectorArtifact(runtime)
		if artErr != nil {
			return nil, artErr
		}
		connectorSHA256 = hooks.SHA256HexString(string(artifact))
		targetTier = "stateless_fallback"
		preferredCipherSuite = uint8(envelope.SuiteChaCha20HMACSHA256)
		built = hooks.GenerateASPWithConnTag(pskHex, siteBaseIDHex, connectorSHA256[:12], withHash)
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
		DeployGuide: built.DeployGuide, RollbackGuide: built.RollbackGuide,
		SHA256: built.SHA256, ConnectorSHA256: connectorSHA256, SiteBaseIDHex: siteBaseIDHex,
		Artifacts:         copyHookArtifacts(built.Artifacts),
		ConnectionPatch:   buildConnectionPatch(withHash),
		AvailableProfiles: profiles, TrafficProfile: &withHash,
		TrafficProfileID: withHash.ID, TrafficProfileHash: withHash.Hash,
		TargetTier: targetTier, PreferredCipherSuite: preferredCipherSuite,
	}, nil
}

func (e *Engine) dotnetConnectorSHA256(targetVersion string) (string, error) {
	flags := uint32(0)
	switch targetVersion {
	case hooks.DotNetTargetNet8:
		flags = hooks.DotNetFlagNet8
	case hooks.DotNetTargetNet45:
		flags = hooks.DotNetFlagNet45
	}
	var (
		artifact []byte
		err      error
	)
	if e.connectorArtifactForFlags != nil {
		artifact, err = e.connectorArtifactForFlags("dotnet", flags)
	} else if e.connectorArtifact != nil {
		artifact, err = e.connectorArtifact("dotnet")
	} else {
		return "", fmt.Errorf("%w: connector artifact resolver is unavailable", hooks.ErrInvalidInput)
	}
	if err != nil {
		return "", err
	}
	return hooks.SHA256HexString(string(artifact)), nil
}

func advancedDotNetHooksResult(result *dotnetgen.Result) *hooks.BuildResult {
	artifacts := make([]hooks.Artifact, len(result.Artifacts))
	for index, artifact := range result.Artifacts {
		artifacts[index] = hooks.Artifact{
			Filename:    artifact.Filename,
			ContentType: artifact.ContentType,
			Encoding:    artifact.Encoding,
			Content:     artifact.Content,
			SHA256:      artifact.SHA256,
		}
	}
	return &hooks.BuildResult{
		Runtime:       "dotnet",
		Profile:       result.Profile,
		Filename:      result.Filename,
		ContentType:   result.ContentType,
		Content:       result.Content,
		DeployGuide:   result.DeployGuide,
		RollbackGuide: result.RollbackGuide,
		SHA256:        result.SHA256,
		Artifacts:     artifacts,
	}
}

func copyHookArtifacts(in []hooks.Artifact) []Artifact {
	if len(in) == 0 {
		return nil
	}
	out := make([]Artifact, len(in))
	for index, artifact := range in {
		out[index] = Artifact{
			Filename:    artifact.Filename,
			ContentType: artifact.ContentType,
			Encoding:    artifact.Encoding,
			Content:     artifact.Content,
			SHA256:      artifact.SHA256,
		}
	}
	return out
}

func hasProfile(profiles []ScriptProfile, id string) bool {
	for _, profile := range profiles {
		if profile.ID == id {
			return true
		}
	}
	return false
}

func isPipelineInterceptDotNetComponent(component string) bool {
	switch component {
	case dotnetgen.ComponentMiddleware,
		dotnetgen.ComponentStartupFilter,
		dotnetgen.ComponentMVCFilter,
		dotnetgen.ComponentHTTPModule:
		return true
	default:
		return false
	}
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
