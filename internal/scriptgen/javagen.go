package scriptgen

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"noone/internal/builder/hooks"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
	"noone/internal/javagen"
)

// GenerateWithOptions generates a script/artifact set, routing advanced Java options to javagen CLI when provided.
func GenerateWithOptions(ctx context.Context, runtime, profile, pskHex string, javaOpts *javagen.JavaOptions) (*GeneratedScript, error) {
	if strings.EqualFold(strings.TrimSpace(runtime), "java") && javaOpts != nil {
		return generateJavaCLI(ctx, pskHex, *javaOpts)
	}
	return GenerateWithProfile(runtime, profile, pskHex)
}

func generateJavaCLI(ctx context.Context, pskHex string, opts javagen.JavaOptions) (*GeneratedScript, error) {
	shellTool, _ := javagen.NormalizeShellTool(opts.ShellTool)
	isSuo5 := shellTool == "suo5"

	var boundTrafficProfile *traffic.TrafficProfile
	if !isSuo5 {
		trafficProfile := traffic.DefaultTrafficProfile()
		if opts.TrafficProfile != nil {
			withHash, err := opts.TrafficProfile.WithHash()
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
			}
			trafficProfile = withHash
			opts.TrafficProfile = &trafficProfile
		}
		boundTrafficProfile = &trafficProfile
	} else {
		opts.TrafficProfile = nil
		opts.TrafficMatch = nil
	}
	resp, err := javagen.DefaultRunner().Generate(ctx, pskHex, opts)
	if err != nil {
		return nil, err
	}
	if len(resp.Artifacts) == 0 {
		return nil, fmt.Errorf("javagen returned empty artifacts")
	}

	artifacts := make([]ScriptArtifact, len(resp.Artifacts))
	for i, a := range resp.Artifacts {
		artifacts[i] = ScriptArtifact{
			Filename:    a.Filename,
			ContentType: a.ContentType,
			Encoding:    a.Encoding,
			Content:     a.Content,
			SHA256:      a.SHA256,
		}
	}

	primary := artifacts[0]
	var patch *ConnectionPatch
	hasProfileMatch := opts.TrafficProfile != nil && len(opts.TrafficProfile.Request.Match) > 0
	if !isSuo5 && !hasProfileMatch && opts.TrafficMatch != nil {
		mode := strings.ToLower(strings.TrimSpace(opts.TrafficMatch.Mode))
		name := strings.TrimSpace(opts.TrafficMatch.Name)
		val := strings.TrimSpace(opts.TrafficMatch.Value)
		if name != "" {
			switch mode {
			case "header":
				if strings.EqualFold(name, "User-Agent") {
					val = hooks.EmbedTokenInFakeUserAgent(val)
				}
				patch = &ConnectionPatch{
					SuggestedHeaders: map[string]string{name: val},
				}
			case "req_param":
				patch = &ConnectionPatch{
					SuggestedQueryParams: map[string]string{name: val},
				}
			}
		}
	}
	if !isSuo5 && opts.TrafficProfile != nil {
		if patch == nil {
			patch = &ConnectionPatch{}
		}
		for _, rule := range opts.TrafficProfile.Request.Match {
			if !strings.EqualFold(strings.TrimSpace(rule.Op), "exact") || strings.TrimSpace(rule.Value) == "" || strings.Contains(rule.Value, "{{") {
				continue
			}
			switch strings.ToLower(rule.Location) {
			case "header":
				if patch.SuggestedHeaders == nil {
					patch.SuggestedHeaders = map[string]string{}
				}
				patch.SuggestedHeaders[rule.Name] = rule.Value
			case "query":
				if patch.SuggestedQueryParams == nil {
					patch.SuggestedQueryParams = map[string]string{}
				}
				patch.SuggestedQueryParams[rule.Name] = rule.Value
			}
		}
		if len(patch.SuggestedHeaders) == 0 && len(patch.SuggestedQueryParams) == 0 {
			patch = nil
		}
	}

	profileID := fmt.Sprintf("javagen:%s-%s-%s",
		strings.ToLower(strings.TrimSpace(opts.Container)),
		strings.ToLower(strings.TrimSpace(opts.Component)),
		strings.ToLower(strings.TrimSpace(opts.Packer)),
	)

	psk, err := hex.DecodeString(strings.TrimSpace(pskHex))
	if err != nil {
		return nil, err
	}
	var siteBaseID [envelope.SiteBaseIDSize]byte
	if explicit := strings.ToLower(strings.TrimSpace(opts.SiteBaseIDHex)); explicit != "" {
		decoded, decodeErr := hex.DecodeString(explicit)
		if decodeErr == nil && len(decoded) == envelope.SiteBaseIDSize {
			copy(siteBaseID[:], decoded)
		} else {
			siteBaseID, err = envelope.DefaultSiteBaseID(psk)
			if err != nil {
				return nil, err
			}
		}
	} else {
		siteBaseID, err = envelope.DefaultSiteBaseID(psk)
		if err != nil {
			return nil, err
		}
	}

	var probe *ProbeResult
	if resp.Probe != nil {
		probe = &ProbeResult{
			Enabled:        resp.Probe.Enabled,
			Method:         resp.Probe.Method,
			RespHeaderName: resp.Probe.RespHeaderName,
		}
	}

	var trafficProfileID, trafficProfileHash string
	if boundTrafficProfile != nil {
		trafficProfileID = boundTrafficProfile.ID
		trafficProfileHash = boundTrafficProfile.Hash
	}

	targetTier := "java5_baseline"
	preferredSuite := uint8(envelope.SuiteAES128CTRHMACSHA256)
	if !isSuo5 && opts.TargetJDK >= 8 {
		targetTier = "jdk8_modern"
		preferredSuite = uint8(envelope.SuiteAES128GCM)
	}

	return &GeneratedScript{
		Runtime:              "java",
		Profile:              profileID,
		Filename:             primary.Filename,
		ContentType:          primary.ContentType,
		Content:              primary.Content,
		DeployGuide:          resp.DeployGuide,
		RollbackGuide:        resp.RollbackGuide,
		SHA256:               primary.SHA256,
		ConnectorSHA256:      resp.ConnectorSHA256,
		SiteBaseIDHex:        hex.EncodeToString(siteBaseID[:]),
		Artifacts:            artifacts,
		ConnectionPatch:      patch,
		AvailableProfiles:    ProfilesForRuntime("java"),
		TrafficProfile:       boundTrafficProfile,
		TrafficProfileID:     trafficProfileID,
		TrafficProfileHash:   trafficProfileHash,
		Probe:                probe,
		TargetTier:           targetTier,
		PreferredCipherSuite: preferredSuite,
	}, nil
}
