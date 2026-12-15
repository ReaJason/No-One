package scriptgen

import (
	"errors"

	"noone/internal/builder"
	"noone/internal/builder/hooks"
	"noone/internal/comm/traffic"
)

var (
	ErrInvalidInput = hooks.ErrInvalidInput
	generator       = builder.NewGenerator()
)

type FakeUATemplate = hooks.FakeUATemplate

func FakeUserAgentTemplates() []FakeUATemplate {
	return hooks.FakeUserAgentTemplates()
}

func EmbedTokenInFakeUserAgent(token string) string {
	return hooks.EmbedTokenInFakeUserAgent(token)
}

func ExtractTokenFromFakeUserAgent(userAgent string) (string, bool) {
	return hooks.ExtractTokenFromFakeUserAgent(userAgent)
}

const RedactedPSKPlaceholder = builder.RedactedPSKPlaceholder

func redactScriptPreview(content, pskHex string) string {
	return builder.RedactPreview(content, pskHex)
}

func ProfilesForRuntime(runtime string) []ScriptProfile {
	profiles := generator.ProfilesForRuntime(runtime)
	out := make([]ScriptProfile, len(profiles))
	for i, profile := range profiles {
		out[i] = ScriptProfile{ID: profile.ID, Label: profile.Label, Filename: profile.Filename}
	}
	return out
}

func PreservesExistingUserAgentForGate(existing, gate string) bool {
	return hooks.PreservesExistingUserAgentForGate(existing, gate)
}

func Generate(runtime, pskHex string) (*GeneratedScript, error) {
	return GenerateWithProfile(runtime, "", pskHex)
}

func GenerateWithProfile(runtime, profile, pskHex string) (*GeneratedScript, error) {
	tp := traffic.DefaultTrafficProfile()
	return generateWithTraffic(runtime, profile, pskHex, &tp)
}

func GenerateWithTrafficProfile(runtime, profile, pskHex string, trafficProfile *traffic.TrafficProfile) (*GeneratedScript, error) {
	tp := traffic.DefaultTrafficProfile()
	if trafficProfile != nil {
		tp = *trafficProfile
	}
	return generateWithTraffic(runtime, profile, pskHex, &tp)
}

func generateWithTraffic(runtime, profile, pskHex string, tp *traffic.TrafficProfile) (*GeneratedScript, error) {
	result, err := generator.Build(builder.BuildRequest{
		Runtime: runtime, Profile: profile, PSKHex: pskHex, TrafficProfile: tp,
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("builder returned nil result")
	}
	return &GeneratedScript{
		Runtime: result.Runtime, Profile: result.Profile, Filename: result.Filename,
		ContentType: result.ContentType, Content: result.Content, PreviewContent: result.PreviewContent,
		DeployGuide: result.DeployGuide, RollbackGuide: result.RollbackGuide,
		SHA256: result.SHA256, ConnectorSHA256: result.ConnectorSHA256, SiteBaseIDHex: result.SiteBaseIDHex,
		ConnectionPatch: result.ConnectionPatch, Artifacts: result.Artifacts,
		AvailableProfiles: ProfilesForRuntime(runtime), TrafficProfile: result.TrafficProfile,
		TrafficProfileID: result.TrafficProfileID, TrafficProfileHash: result.TrafficProfileHash,
	}, nil
}
