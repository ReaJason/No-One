package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"noone/internal/comm/traffic"
	"noone/internal/javagen"
	"noone/internal/scriptgen"
	"noone/internal/store"
)

// MaxFileShellSourceBytes bounds the pasted/uploaded file-based shell content.
const MaxFileShellSourceBytes = 4 * 1024 * 1024

var (
	fileShellPSKPattern        = regexp.MustCompile(`NN_PSK_HEX\s*=\s*"([0-9a-fA-F]{64})"`)
	fileShellSiteBaseIDPattern = regexp.MustCompile(`NN_SITE_BASE_ID_HEX\s*=\s*"([0-9a-fA-F]{24})"`)
)

// FileShellIdentity is the embedded connection identity extracted from a
// generated file-based NoOne Java JSP shell.
type FileShellIdentity struct {
	PSKHex        string `json:"psk_hex"`
	SiteBaseIDHex string `json:"site_base_id_hex"`
}

// ExtractFileShellIdentity parses the compiled NN_PSK_HEX and
// NN_SITE_BASE_ID_HEX constants from a file-based NoOne Java JSP script.
func ExtractFileShellIdentity(source string) (*FileShellIdentity, error) {
	pskMatch := fileShellPSKPattern.FindStringSubmatch(source)
	siteMatch := fileShellSiteBaseIDPattern.FindStringSubmatch(source)
	if len(pskMatch) < 2 || len(siteMatch) < 2 {
		return nil, fmt.Errorf("%w: source is not a NoOne Java file-based shell (missing NN_PSK_HEX or NN_SITE_BASE_ID_HEX)", ErrInvalidInput)
	}
	return &FileShellIdentity{
		PSKHex:        strings.ToLower(pskMatch[1]),
		SiteBaseIDHex: strings.ToLower(siteMatch[1]),
	}, nil
}

// ConvertFileToMemory regenerates a file-based NoOne Java shell as an in-memory
// Java memory-shell injector using the same PSK/site identity and the selected
// TrafficProfile contract. The generated artifact is still an injector payload;
// injecting it into the target JVM and removing the original file stays an
// explicit operator action described by the generated guides.
func (s *Service) ConvertFileToMemory(ctx context.Context, runtime, profile, sourceScript string, javaOpts *javagen.JavaOptions, trafficProfile *traffic.TrafficProfile) (*PreviewScriptResult, error) {
	if strings.ToLower(strings.TrimSpace(runtime)) != "java" {
		return nil, fmt.Errorf("%w: file-to-memory conversion supports generated Java JSP file shells only", ErrInvalidInput)
	}
	if strings.TrimSpace(sourceScript) == "" {
		return nil, fmt.Errorf("%w: source_script is required", ErrInvalidInput)
	}
	if len(sourceScript) > MaxFileShellSourceBytes {
		return nil, fmt.Errorf("%w: source_script exceeds %d bytes", ErrInvalidInput, MaxFileShellSourceBytes)
	}
	if javaOpts == nil {
		return nil, fmt.Errorf("%w: java_options is required for file-to-memory conversion", ErrInvalidInput)
	}
	identity, err := ExtractFileShellIdentity(sourceScript)
	if err != nil {
		return nil, err
	}
	var matchedSite *store.Site
	if s != nil && s.store != nil {
		if sites, listErr := s.store.ListSites(ctx, false); listErr == nil {
			for i := range sites {
				candidate := &sites[i]
				if candidate.Runtime != "java" {
					continue
				}
				if candidate.SiteBaseIDHex != "" && strings.EqualFold(candidate.SiteBaseIDHex, identity.SiteBaseIDHex) {
					matchedSite = candidate
					break
				}
				if candidate.SiteBaseIDHex == "" && candidate.PSKHex != "" && strings.EqualFold(candidate.PSKHex, identity.PSKHex) {
					matchedSite = candidate
					break
				}
			}
		}
	}
	tp := traffic.DefaultTrafficProfile()
	if trafficProfile != nil {
		withHash, hashErr := trafficProfile.WithHash()
		if hashErr != nil {
			return nil, fmt.Errorf("%w: traffic_profile: %w", ErrInvalidInput, hashErr)
		}
		tp = withHash
	} else if matchedSite != nil && matchedSite.TrafficProfile != nil {
		withHash, hashErr := matchedSite.TrafficProfile.WithHash()
		if hashErr != nil {
			return nil, fmt.Errorf("%w: traffic_profile: %w", ErrInvalidInput, hashErr)
		}
		tp = withHash
	}
	options := *javaOpts
	// The conversion keeps the NoOne connector contract; Suo5 has its own
	// protocol and is generated through the normal advanced JavaGen flow.
	options.ShellTool = "noone"
	options.SiteBaseIDHex = identity.SiteBaseIDHex
	options.TrafficProfile = &tp
	gen, err := scriptgen.GenerateWithOptions(ctx, "java", profile, identity.PSKHex, &options)
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	res := &PreviewScriptResult{Script: gen, PSKHex: identity.PSKHex}
	if matchedSite != nil {
		res.MatchedSiteID = matchedSite.ID
		res.MatchedSiteName = matchedSite.Name
		res.MatchedTrafficProfileID = matchedSite.TrafficProfileID
		res.MatchedTrafficProfileHash = matchedSite.TrafficProfileHash
	}
	return res, nil
}
