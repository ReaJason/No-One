package app

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/relay"
	"noone/internal/comm/tlsfp"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

const (
	SiteShareFormatVersion   = 1
	SiteShareSchemePrefix    = "noone://site/v1/"
	MaxSiteShareBatchSize    = 100
	MaxSiteShareTokenChars   = 64 * 1024
	MaxSiteShareDecodedBytes = 256 * 1024
	MaxSiteShareNameRunes    = 256
	MaxSiteShareCACertBytes  = 64 * 1024

	ShareConflictUpdateExisting = "update_existing"
	ShareConflictSkipExisting   = "skip_existing"
	ShareConflictCreate         = "create"

	ShareProxyKeep     = "keep"
	ShareProxyClear    = "clear"
	ShareProxyOverride = "override"
)

var reCandidateShareURI = regexp.MustCompile(`(?i)noone://[^\s"'<>` + "`" + `]+`)

type SiteSharePayload struct {
	Version             int                    `json:"v"`
	Name                string                 `json:"name"`
	Runtime             string                 `json:"runtime"`
	Endpoint            string                 `json:"endpoint"`
	PSKHex              string                 `json:"psk_hex"`
	SiteBaseIDHex       string                 `json:"site_base_id_hex,omitempty"`
	TrafficProfile      traffic.TrafficProfile `json:"traffic_profile"`
	DeployedTrafficHash string                 `json:"deployed_traffic_hash,omitempty"`
	ProxyURL            string                 `json:"proxy_url,omitempty"`
	TLSVerify           bool                   `json:"tls_verify,omitempty"`
	CACertPEM           string                 `json:"ca_cert_pem,omitempty"`
	TLSFingerprint      string                 `json:"tls_fingerprint,omitempty"`
	TLSJA3              string                 `json:"tls_ja3,omitempty"`
	CustomHeaders       map[string]string      `json:"custom_headers,omitempty"`
	CustomQueryParams   map[string]string      `json:"custom_query_params,omitempty"`
	PreferredStreamMode string                 `json:"preferred_stream_mode,omitempty"`
	GroupPath           []string               `json:"group_path,omitempty"`
	EnvTags             []string               `json:"env_tags,omitempty"`
	RelayPipeline       *relay.PipelineSpec    `json:"relay_pipeline,omitempty"`
	RelayVars           map[string]string      `json:"relay_vars,omitempty"`
}

type CreateSiteShareLinksInput struct {
	SiteIDs      []string `json:"site_ids"`
	IncludeProxy bool     `json:"include_proxy"`
}

type SiteShareLinkItem struct {
	SiteID          string `json:"site_id"`
	SiteName        string `json:"site_name"`
	Runtime         string `json:"runtime"`
	Endpoint        string `json:"endpoint"`
	HasProxy        bool   `json:"has_proxy"`
	HasSiteProxy    bool   `json:"has_site_proxy,omitempty"`
	IsLoopbackProxy bool   `json:"is_loopback_proxy"`
	ShareLink       string `json:"share_link"`
}

type ConflictSiteSummary struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	GroupID        string `json:"group_id"`
	Archived       bool   `json:"archived"`
	SameCredential bool   `json:"same_credential"`
}

type ParsedSiteShareItem struct {
	Index                 int                  `json:"index"`
	RawLink               string               `json:"raw_link"`
	Valid                 bool                 `json:"valid"`
	ErrorCode             string               `json:"error_code,omitempty"`
	ErrorMessage          string               `json:"error_message,omitempty"`
	Payload               *SiteSharePayload    `json:"payload,omitempty"`
	HasProxy              bool                 `json:"has_proxy"`
	IsLoopbackProxy       bool                 `json:"is_loopback_proxy"`
	ClearsSiteProxy       bool                 `json:"clears_site_proxy,omitempty"`
	TrafficProfileName    string               `json:"traffic_profile_name,omitempty"`
	ContractHash          string               `json:"contract_hash,omitempty"`
	MatchedLocalProfileID string               `json:"matched_local_profile_id,omitempty"`
	ConflictSite          *ConflictSiteSummary `json:"conflict_site,omitempty"`
}

type ImportSiteShareInput struct {
	RawText           string   `json:"raw_text,omitempty"`
	Links             []string `json:"links,omitempty"`
	GroupID           string   `json:"group_id,omitempty"`
	PreserveGroupPath bool     `json:"preserve_group_path"`
	ConflictPolicy    string   `json:"conflict_policy"`
	ProxyMode         string   `json:"proxy_mode"`
	OverrideProxyURL  string   `json:"override_proxy_url,omitempty"`
	NameOverride      string   `json:"name_override,omitempty"`
}

type ImportSiteShareItemResult struct {
	Index            int         `json:"index"`
	Action           string      `json:"action"` // created | updated | skipped
	Site             *store.Site `json:"site"`
	SiteProxyCleared bool        `json:"site_proxy_cleared,omitempty"`
}

type ImportSiteShareResult struct {
	Created          []*store.Site               `json:"created"`
	Updated          []*store.Site               `json:"updated"`
	Skipped          []*store.Site               `json:"skipped"`
	Items            []ImportSiteShareItemResult `json:"items"`
	SiteProxyCleared bool                        `json:"site_proxy_cleared,omitempty"`
}

func resolveSiteBaseID(psk []byte, siteBaseIDHex string) ([envelope.SiteBaseIDSize]byte, error) {
	trimmed := strings.ToLower(strings.TrimSpace(siteBaseIDHex))
	if trimmed == "" {
		return envelope.DefaultSiteBaseID(psk)
	}
	raw, err := hex.DecodeString(trimmed)
	if err != nil || len(raw) != envelope.SiteBaseIDSize {
		return [envelope.SiteBaseIDSize]byte{}, fmt.Errorf("%w: site_base_id_hex must be %d hexadecimal characters", ErrInvalidInput, envelope.SiteBaseIDSize*2)
	}
	var out [envelope.SiteBaseIDSize]byte
	copy(out[:], raw)
	return out, nil
}

func IsLoopbackProxyURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func sanitizeShareSiteName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("%w: site name is required", ErrInvalidInput)
	}
	if hasControlChars(name) {
		return "", fmt.Errorf("%w: site name must not contain control characters", ErrInvalidInput)
	}
	if utf8.RuneCountInString(name) > MaxSiteShareNameRunes {
		return "", fmt.Errorf("%w: site name must be at most %d characters", ErrInvalidInput, MaxSiteShareNameRunes)
	}
	return name, nil
}

func buildSiteGroupPath(groupByID map[string]store.SiteGroup, groupID string) []string {
	cur := strings.TrimSpace(groupID)
	if cur == "" || cur == store.DefaultGroupID {
		return nil
	}
	var reversed []string
	seen := make(map[string]bool, MaxGroupDepth+1)
	for cur != "" && cur != store.DefaultGroupID && !seen[cur] {
		seen[cur] = true
		g, ok := groupByID[cur]
		if !ok || g.IsDefault {
			break
		}
		reversed = append(reversed, g.Name)
		if g.ParentID == nil {
			break
		}
		cur = strings.TrimSpace(*g.ParentID)
	}
	if len(reversed) == 0 {
		return nil
	}
	out := make([]string, len(reversed))
	for i := range reversed {
		out[i] = reversed[len(reversed)-1-i]
	}
	return out
}

func EncodeSiteShareLink(payload SiteSharePayload) (string, error) {
	payload.Version = SiteShareFormatVersion
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal site share payload: %w", err)
	}
	var compressed bytes.Buffer
	zw, err := zlib.NewWriterLevel(&compressed, zlib.BestCompression)
	if err != nil {
		return "", fmt.Errorf("create zlib writer: %w", err)
	}
	if _, err := zw.Write(rawJSON); err != nil {
		_ = zw.Close()
		return "", fmt.Errorf("compress site share payload: %w", err)
	}
	if err := zw.Close(); err != nil {
		return "", fmt.Errorf("finalize site share compression: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(compressed.Bytes())
	return SiteShareSchemePrefix + token, nil
}

func ExtractSiteShareLinks(rawText string, explicitLinks []string) []string {
	var candidates []string
	for _, item := range explicitLinks {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		matched := reCandidateShareURI.FindAllString(trimmed, -1)
		if len(matched) > 0 {
			candidates = append(candidates, matched...)
		} else {
			candidates = append(candidates, trimmed)
		}
	}
	if strings.TrimSpace(rawText) != "" {
		candidates = append(candidates, reCandidateShareURI.FindAllString(rawText, -1)...)
	}

	seen := make(map[string]bool, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		cleaned := strings.TrimRight(strings.TrimSpace(c), ",.;)]}，。；）】")
		if cleaned == "" || seen[cleaned] {
			continue
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	return out
}

func DecodeAndValidateSiteShareLink(rawLink string) (*SiteSharePayload, string, error) {
	trimmed := strings.TrimSpace(rawLink)
	if trimmed == "" {
		return nil, "invalid_share_link", fmt.Errorf("%w: share link is empty", ErrInvalidInput)
	}
	if len(trimmed) > MaxSiteShareTokenChars {
		return nil, "payload_too_large", fmt.Errorf("%w: share link exceeds %d characters", ErrInvalidInput, MaxSiteShareTokenChars)
	}
	const schemeSitePrefix = "noone://site/"
	if len(trimmed) < len(schemeSitePrefix) || !strings.EqualFold(trimmed[:len(schemeSitePrefix)], schemeSitePrefix) {
		return nil, "invalid_share_link", fmt.Errorf("%w: share link must start with %s", ErrInvalidInput, SiteShareSchemePrefix)
	}
	rest := trimmed[len(schemeSitePrefix):]
	slashIdx := strings.IndexByte(rest, '/')
	if slashIdx <= 1 || (rest[0] != 'v' && rest[0] != 'V') {
		return nil, "invalid_share_link", fmt.Errorf("%w: invalid share link version segment", ErrInvalidInput)
	}
	verNum, verErr := strconv.Atoi(rest[1:slashIdx])
	if verErr != nil || verNum <= 0 {
		return nil, "invalid_share_link", fmt.Errorf("%w: invalid share link version segment", ErrInvalidInput)
	}
	if verNum != SiteShareFormatVersion {
		return nil, "unsupported_version", fmt.Errorf("%w: unsupported share link version v%d", ErrInvalidInput, verNum)
	}
	token := strings.TrimRight(rest[slashIdx+1:], "=")
	if token == "" {
		return nil, "invalid_share_link", fmt.Errorf("%w: share link payload is empty", ErrInvalidInput)
	}
	compressed, b64Err := base64.RawURLEncoding.DecodeString(token)
	if b64Err != nil || len(compressed) == 0 {
		return nil, "corrupt_share_link", fmt.Errorf("%w: malformed base64url share link payload", ErrInvalidInput)
	}
	zr, zErr := zlib.NewReader(bytes.NewReader(compressed))
	if zErr != nil {
		return nil, "corrupt_share_link", fmt.Errorf("%w: corrupt share link compression header", ErrInvalidInput)
	}
	rawJSON, readErr := io.ReadAll(io.LimitReader(zr, MaxSiteShareDecodedBytes+1))
	closeErr := zr.Close()
	if len(rawJSON) > MaxSiteShareDecodedBytes {
		return nil, "payload_too_large", fmt.Errorf("%w: decoded share payload exceeds %d bytes", ErrInvalidInput, MaxSiteShareDecodedBytes)
	}
	if readErr != nil || closeErr != nil {
		return nil, "corrupt_share_link", fmt.Errorf("%w: corrupt share link compressed stream", ErrInvalidInput)
	}

	var payload SiteSharePayload
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		return nil, "corrupt_share_link", fmt.Errorf("%w: invalid share payload JSON", ErrInvalidInput)
	}
	if payload.Version != SiteShareFormatVersion {
		return nil, "unsupported_version", fmt.Errorf("%w: unsupported share payload version %d", ErrInvalidInput, payload.Version)
	}

	name, err := sanitizeShareSiteName(payload.Name)
	if err != nil {
		return nil, "invalid_input", err
	}
	payload.Name = name

	switch payload.Runtime {
	case "java", "php", "dotnet", "nodejs", "asp":
	default:
		return nil, "invalid_input", fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, payload.Runtime)
	}

	ep, err := validateEndpointURL(payload.Endpoint)
	if err != nil {
		return nil, errorCodeOf(err), err
	}
	if ep == "" {
		return nil, "invalid_endpoint", fmt.Errorf("%w: endpoint URL is required in share payload", ErrInvalidInput)
	}
	payload.Endpoint = ep

	pskTrimmed := strings.ToLower(strings.TrimSpace(payload.PSKHex))
	pskBytes, pskErr := hex.DecodeString(pskTrimmed)
	if pskErr != nil || len(pskBytes) != envelope.KeySize {
		return nil, "invalid_input", fmt.Errorf("%w: psk_hex must be 64 hexadecimal characters", ErrInvalidInput)
	}
	payload.PSKHex = pskTrimmed

	baseTrimmed := strings.ToLower(strings.TrimSpace(payload.SiteBaseIDHex))
	if baseTrimmed != "" {
		baseID, baseErr := resolveSiteBaseID(pskBytes, baseTrimmed)
		if baseErr != nil {
			return nil, "invalid_input", baseErr
		}
		defaultBase, defErr := envelope.DefaultSiteBaseID(pskBytes)
		if defErr == nil && baseID == defaultBase {
			payload.SiteBaseIDHex = ""
		} else {
			payload.SiteBaseIDHex = hex.EncodeToString(baseID[:])
		}
	} else {
		payload.SiteBaseIDHex = ""
	}

	proxyNorm, proxyErr := carrier.ValidateProxyURL(payload.ProxyURL)
	if proxyErr != nil {
		return nil, errorCodeOf(proxyErr), proxyErr
	}
	payload.ProxyURL = proxyNorm

	caCert := strings.TrimSpace(payload.CACertPEM)
	if len(caCert) > MaxSiteShareCACertBytes {
		return nil, "payload_too_large", fmt.Errorf("%w: ca_cert_pem exceeds %d bytes", ErrInvalidInput, MaxSiteShareCACertBytes)
	}
	if strings.IndexByte(caCert, 0) >= 0 {
		return nil, "invalid_input", fmt.Errorf("%w: ca_cert_pem must not contain NUL bytes", ErrInvalidInput)
	}
	payload.CACertPEM = caCert

	normFP, normJA3, _, tlsErr := tlsfp.ValidateConfig(payload.TLSFingerprint, payload.TLSJA3)
	if tlsErr != nil {
		return nil, "invalid_input", fmt.Errorf("%w: %w", ErrInvalidInput, tlsErr)
	}
	payload.TLSFingerprint = normFP
	payload.TLSJA3 = normJA3

	validHeaders, hdrErr := carrier.ValidateCustomHeaders(payload.CustomHeaders)
	if hdrErr != nil {
		return nil, errorCodeOf(hdrErr), hdrErr
	}
	payload.CustomHeaders = validHeaders

	validQuery, qryErr := carrier.ValidateCustomQueryParams(payload.CustomQueryParams)
	if qryErr != nil {
		return nil, errorCodeOf(qryErr), qryErr
	}
	payload.CustomQueryParams = validQuery

	streamMode := strings.TrimSpace(payload.PreferredStreamMode)
	if err := store.ValidatePreferredStreamMode(streamMode); err != nil {
		return nil, "invalid_input", fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	payload.PreferredStreamMode = streamMode

	alignedProfile := alignProfileWithSitePSK(payload.TrafficProfile, payload.PSKHex)
	if strings.TrimSpace(alignedProfile.Name) == "" {
		alignedProfile.Name = "Shared Traffic Profile"
	}
	if err := alignedProfile.Validate(); err != nil {
		return nil, "invalid_input", fmt.Errorf("%w: invalid traffic profile: %w", ErrInvalidInput, err)
	}
	withHash, hashErr := alignedProfile.WithHash()
	if hashErr != nil {
		return nil, "invalid_input", fmt.Errorf("%w: invalid traffic profile: %w", ErrInvalidInput, hashErr)
	}
	payload.TrafficProfile = withHash

	deployedHash := strings.ToLower(strings.TrimSpace(payload.DeployedTrafficHash))
	if deployedHash != "" {
		if _, err := hex.DecodeString(deployedHash); err != nil || len(deployedHash) != 64 {
			return nil, "invalid_input", fmt.Errorf("%w: deployed_traffic_hash must be 64 hexadecimal characters", ErrInvalidInput)
		}
	}
	payload.DeployedTrafficHash = deployedHash

	cleanedGroupPath, gpErr := sanitizeShareGroupPath(payload.GroupPath)
	if gpErr != nil {
		return nil, "invalid_input", gpErr
	}
	payload.GroupPath = cleanedGroupPath

	payload.EnvTags = sanitizeShareEnvTags(payload.EnvTags)
	if payload.RelayPipeline != nil {
		rp := payload.RelayPipeline.WithHash()
		if strings.TrimSpace(rp.Name) == "" {
			rp.Name = "Shared Relay Pipeline"
		}
		if strings.TrimSpace(rp.ID) == "" {
			rp.ID = "shared-relay"
		}
		rp.SiteCount = 0
		if err := rp.Validate(); err != nil {
			return nil, "invalid_input", fmt.Errorf("%w: invalid relay pipeline: %w", ErrInvalidInput, err)
		}
		validatedVars, rvErr := relay.ValidateRelayVars(rp, payload.RelayVars)
		if rvErr != nil {
			return nil, "invalid_input", fmt.Errorf("%w: invalid relay vars: %w", ErrInvalidInput, rvErr)
		}
		payload.RelayPipeline = &rp
		payload.RelayVars = validatedVars
	} else {
		payload.RelayVars = nil
	}
	return &payload, "", nil
}

func alignProfileWithSitePSK(profile traffic.TrafficProfile, sitePSKHex string) traffic.TrafficProfile {
	normPSK := strings.ToLower(strings.TrimSpace(sitePSKHex))
	pw := strings.TrimSpace(profile.Password)
	if pw != "" {
		if _, derivedHex, err := traffic.DerivePSKFromPassword(pw); err == nil && strings.EqualFold(derivedHex, normPSK) {
			profile.Password = pw
			profile.PSKHex = normPSK
			return profile
		}
	}
	profile.Password = normPSK
	profile.PSKHex = normPSK
	return profile
}

func sanitizeShareGroupPath(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for i, seg := range raw {
		norm, err := normalizeGroupName(seg)
		if err != nil {
			return nil, err
		}
		if hasControlChars(norm) {
			return nil, fmt.Errorf("%w: group name must not contain control characters", ErrInvalidInput)
		}
		if i == 0 && strings.EqualFold(norm, store.DefaultGroupName) {
			continue
		}
		out = append(out, norm)
	}
	if len(out) > MaxGroupDepth {
		return nil, fmt.Errorf("%w: group_path exceeds maximum nesting depth %d", ErrInvalidInput, MaxGroupDepth)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func sanitizeShareEnvTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || len(trimmed) > 64 || hasControlChars(trimmed) || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
		if len(out) >= 16 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Service) BuildSiteShareLinks(ctx context.Context, in CreateSiteShareLinksInput) ([]SiteShareLinkItem, error) {
	return s.BuildSiteShareLinksAs(ctx, AdminActor(), in)
}

func (s *Service) BuildSiteShareLinksAs(ctx context.Context, actor Actor, in CreateSiteShareLinksInput) ([]SiteShareLinkItem, error) {
	seen := make(map[string]bool, len(in.SiteIDs))
	ids := make([]string, 0, len(in.SiteIDs))
	for _, rawID := range in.SiteIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: at least one site_id is required", ErrInvalidInput)
	}
	if len(ids) > MaxSiteShareBatchSize {
		return nil, fmt.Errorf("%w: cannot share more than %d sites in one request", ErrInvalidInput, MaxSiteShareBatchSize)
	}

	groups, err := s.store.ListSiteGroups(ctx)
	if err != nil {
		return nil, err
	}
	groupByID := make(map[string]store.SiteGroup, len(groups))
	for _, g := range groups {
		groupByID[g.ID] = g
	}

	items := make([]SiteShareLinkItem, 0, len(ids))
	for _, siteID := range ids {
		site, getErr := s.store.GetSite(ctx, siteID)
		if getErr != nil {
			return nil, getErr
		}
		if actor.Type == "mcp" && site.ArchivedAt != nil {
			s.logActivity(ctx, actor, "site.share", site.ID, "", "deny", "site_archived")
			return nil, ErrSiteArchived
		}
		if strings.TrimSpace(site.Endpoint) == "" {
			s.logActivity(ctx, actor, "site.share", site.ID, "", "deny", "invalid_endpoint")
			return nil, fmt.Errorf("%w: site %q has no endpoint configured", ErrInvalidInput, site.Name)
		}
		if !site.CredentialBound {
			s.logActivity(ctx, actor, "site.share", site.ID, "", "deny", "credential_unbound")
			return nil, ErrCredentialUnbound
		}
		pskBytes, pskErr := decodeSitePSK(site)
		if pskErr != nil {
			s.logActivity(ctx, actor, "site.share", site.ID, "", "deny", "credential_missing")
			return nil, ErrCredentialMissing
		}
		pskHex := hex.EncodeToString(pskBytes)
		explicitBaseHex := ""
		if strings.TrimSpace(site.SiteBaseIDHex) != "" {
			baseID, baseErr := resolveSiteBaseID(pskBytes, site.SiteBaseIDHex)
			if baseErr != nil {
				return nil, baseErr
			}
			if defaultBase, defErr := envelope.DefaultSiteBaseID(pskBytes); defErr != nil || baseID != defaultBase {
				explicitBaseHex = hex.EncodeToString(baseID[:])
			}
		}

		var profile traffic.TrafficProfile
		switch {
		case site.TrafficProfile != nil:
			profile = *site.TrafficProfile
		case strings.TrimSpace(site.TrafficProfileID) != "":
			loaded, loadErr := s.resolveTrafficProfile(ctx, site.TrafficProfileID)
			if loadErr == nil && loaded != nil {
				profile = *loaded
			} else {
				profile = traffic.DefaultTrafficProfile()
			}
		default:
			profile = traffic.DefaultTrafficProfile()
		}
		profile = alignProfileWithSitePSK(profile, pskHex)
		withHash, hashErr := profile.WithHash()
		if hashErr != nil {
			return nil, fmt.Errorf("%w: site %q traffic profile invalid: %w", ErrInvalidInput, site.Name, hashErr)
		}

		deployedHash := strings.TrimSpace(site.DeployedTrafficHash)
		if deployedHash == "" && site.LastConnectedAt != nil && strings.TrimSpace(site.PendingTrafficHash) == "" {
			deployedHash = withHash.Hash
		}

		proxyURL := ""
		if in.IncludeProxy {
			proxyURL = strings.TrimSpace(site.ProxyURL)
		}

		var sharedRelay *relay.PipelineSpec
		var sharedRelayVars map[string]string
		if site.RelayPipeline != nil {
			rp := site.RelayPipeline.WithHash()
			rp.SiteCount = 0
			sharedRelay = &rp
			sharedRelayVars = site.RelayVars
		} else if strings.TrimSpace(site.RelayPipelineID) != "" {
			if loaded, loadErr := s.store.GetRelayPipeline(ctx, site.RelayPipelineID); loadErr == nil && loaded != nil {
				rp := loaded.WithHash()
				rp.SiteCount = 0
				sharedRelay = &rp
				sharedRelayVars = site.RelayVars
			}
		}

		payload := SiteSharePayload{
			Version:             SiteShareFormatVersion,
			Name:                site.Name,
			Runtime:             site.Runtime,
			Endpoint:            site.Endpoint,
			PSKHex:              pskHex,
			SiteBaseIDHex:       explicitBaseHex,
			TrafficProfile:      withHash,
			DeployedTrafficHash: deployedHash,
			ProxyURL:            proxyURL,
			TLSVerify:           site.TLSVerify,
			CACertPEM:           strings.TrimSpace(site.CACertPEM),
			TLSFingerprint:      site.TLSFingerprint,
			TLSJA3:              site.TLSJA3,
			CustomHeaders:       site.CustomHeaders,
			CustomQueryParams:   site.CustomQueryParams,
			PreferredStreamMode: strings.TrimSpace(site.PreferredStreamMode),
			GroupPath:           buildSiteGroupPath(groupByID, site.GroupID),
			EnvTags:             site.EnvTags,
			RelayPipeline:       sharedRelay,
			RelayVars:           sharedRelayVars,
		}
		link, encErr := EncodeSiteShareLink(payload)
		if encErr != nil {
			return nil, encErr
		}

		hasProxy := proxyURL != ""
		hasSiteProxy := strings.TrimSpace(site.ProxySiteID) != ""
		loopbackProxy := IsLoopbackProxyURL(proxyURL)
		items = append(items, SiteShareLinkItem{
			SiteID:          site.ID,
			SiteName:        site.Name,
			Runtime:         site.Runtime,
			Endpoint:        site.Endpoint,
			HasProxy:        hasProxy,
			HasSiteProxy:    hasSiteProxy,
			IsLoopbackProxy: loopbackProxy,
			ShareLink:       link,
		})

		s.logActivityWithDetails(ctx, actor, "site.share", site.ID, "", "allow", "ok", &store.ActivityDetails{
			Summary: "Generated site share link",
			Params: map[string]any{
				"site_id":       site.ID,
				"include_proxy": in.IncludeProxy,
			},
			Result: map[string]any{
				"endpoint":             site.Endpoint,
				"runtime":              site.Runtime,
				"has_proxy":            hasProxy,
				"traffic_profile_hash": withHash.Hash,
			},
			HighRisk: true,
		})
	}
	return items, nil
}

func siteConflictKey(endpoint, runtime string) string {
	return strings.ToLower(strings.TrimSpace(runtime)) + "|" + strings.TrimSpace(endpoint)
}

func indexExistingSitesForConflict(sites []store.Site) map[string]store.Site {
	byKey := make(map[string]store.Site, len(sites))
	for _, st := range sites {
		if strings.TrimSpace(st.Endpoint) == "" {
			continue
		}
		key := siteConflictKey(st.Endpoint, st.Runtime)
		existing, exists := byKey[key]
		if !exists {
			byKey[key] = st
			continue
		}
		// Prefer active unarchived sites over archived sites when matching by (endpoint, runtime).
		if existing.ArchivedAt != nil && st.ArchivedAt == nil {
			byKey[key] = st
		}
	}
	return byKey
}

func matchLocalTrafficProfile(records []store.TrafficProfileRecord, contractHash, pskHex string) *store.TrafficProfileRecord {
	normHash := strings.ToLower(strings.TrimSpace(contractHash))
	normPSK := strings.ToLower(strings.TrimSpace(pskHex))
	if normHash == "" || normPSK == "" {
		return nil
	}
	for i := range records {
		rec := &records[i]
		if strings.EqualFold(strings.TrimSpace(rec.ContractHash), normHash) &&
			strings.EqualFold(strings.TrimSpace(rec.PSKHex), normPSK) {
			return rec
		}
	}
	return nil
}

func (s *Service) ParseSiteShareLinks(ctx context.Context, rawText string, explicitLinks []string) ([]ParsedSiteShareItem, error) {
	candidates := ExtractSiteShareLinks(rawText, explicitLinks)
	if len(candidates) == 0 {
		return []ParsedSiteShareItem{}, nil
	}
	if len(candidates) > MaxSiteShareBatchSize {
		return nil, fmt.Errorf("%w: cannot parse more than %d share links at once", ErrInvalidInput, MaxSiteShareBatchSize)
	}

	existingSites, err := s.store.ListSites(ctx, true)
	if err != nil {
		return nil, err
	}
	conflictMap := indexExistingSitesForConflict(existingSites)

	localProfiles, err := s.store.ListTrafficProfiles(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]ParsedSiteShareItem, 0, len(candidates))
	for idx, rawLink := range candidates {
		payload, errCode, decErr := DecodeAndValidateSiteShareLink(rawLink)
		if decErr != nil {
			items = append(items, ParsedSiteShareItem{
				Index:        idx,
				RawLink:      rawLink,
				Valid:        false,
				ErrorCode:    errCode,
				ErrorMessage: decErr.Error(),
			})
			continue
		}

		item := ParsedSiteShareItem{
			Index:              idx,
			RawLink:            rawLink,
			Valid:              true,
			Payload:            payload,
			HasProxy:           payload.ProxyURL != "",
			IsLoopbackProxy:    IsLoopbackProxyURL(payload.ProxyURL),
			TrafficProfileName: payload.TrafficProfile.Name,
			ContractHash:       payload.TrafficProfile.Hash,
		}
		if matched := matchLocalTrafficProfile(localProfiles, payload.TrafficProfile.Hash, payload.PSKHex); matched != nil {
			item.MatchedLocalProfileID = matched.ID
		}
		if existing, ok := conflictMap[siteConflictKey(payload.Endpoint, payload.Runtime)]; ok {
			sameCred := strings.EqualFold(strings.TrimSpace(existing.PSKHex), payload.PSKHex) &&
				strings.EqualFold(strings.TrimSpace(existing.TrafficProfileHash), payload.TrafficProfile.Hash)
			if strings.TrimSpace(existing.ProxySiteID) != "" {
				item.ClearsSiteProxy = true
			}
			item.ConflictSite = &ConflictSiteSummary{
				ID:             existing.ID,
				Name:           existing.Name,
				GroupID:        existing.GroupID,
				Archived:       existing.ArchivedAt != nil,
				SameCredential: sameCred,
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) ImportSiteShareLinks(ctx context.Context, in ImportSiteShareInput) (*ImportSiteShareResult, error) {
	return s.ImportSiteShareLinksAs(ctx, AdminActor(), in)
}

func (s *Service) ImportSiteShareLinksAs(ctx context.Context, actor Actor, in ImportSiteShareInput) (*ImportSiteShareResult, error) {
	switch in.ConflictPolicy {
	case ShareConflictUpdateExisting, ShareConflictSkipExisting, ShareConflictCreate:
	default:
		return nil, fmt.Errorf("%w: unsupported conflict_policy %q", ErrInvalidInput, in.ConflictPolicy)
	}

	var overrideProxyNorm string
	switch in.ProxyMode {
	case ShareProxyKeep, ShareProxyClear:
	case ShareProxyOverride:
		if strings.TrimSpace(in.OverrideProxyURL) == "" {
			return nil, fmt.Errorf("%w: override_proxy_url is required when proxy_mode is override", ErrInvalidInput)
		}
		validated, err := carrier.ValidateProxyURL(in.OverrideProxyURL)
		if err != nil {
			return nil, err
		}
		overrideProxyNorm = validated
	default:
		return nil, fmt.Errorf("%w: unsupported proxy_mode %q", ErrInvalidInput, in.ProxyMode)
	}

	requestedGroupID := in.GroupID
	mcpPrincipal := MCPPrincipalFromContext(ctx)
	if actor.Type == "mcp" && mcpPrincipal != nil && strings.TrimSpace(requestedGroupID) == "" && strings.TrimSpace(mcpPrincipal.DefaultGroupID) != "" {
		requestedGroupID = mcpPrincipal.DefaultGroupID
	}
	baseGroupID, err := s.resolveSiteGroupID(ctx, requestedGroupID)
	if err != nil {
		return nil, err
	}
	if actor.Type == "mcp" && mcpPrincipal != nil && mcpPrincipal.SiteScope == store.MCPSiteScopeGroups && !in.PreserveGroupPath {
		if !s.isGroupAllowedForPrincipal(ctx, mcpPrincipal, baseGroupID) {
			s.logActivity(ctx, actor, "site.import", "", baseGroupID, "deny", "access_denied")
			return nil, ErrAccessDenied
		}
	}

	candidates := ExtractSiteShareLinks(in.RawText, in.Links)
	if len(candidates) == 0 {
		s.logActivity(ctx, actor, "site.import", "", "", "deny", "invalid_input")
		return nil, fmt.Errorf("%w: no site share links found in input", ErrInvalidInput)
	}
	if len(candidates) > MaxSiteShareBatchSize {
		s.logActivity(ctx, actor, "site.import", "", "", "deny", "invalid_input")
		return nil, fmt.Errorf("%w: cannot import more than %d share links at once", ErrInvalidInput, MaxSiteShareBatchSize)
	}

	payloads := make([]*SiteSharePayload, 0, len(candidates))
	for idx, rawLink := range candidates {
		payload, errCode, decErr := DecodeAndValidateSiteShareLink(rawLink)
		if decErr != nil {
			if errCode == "" {
				errCode = "invalid_input"
			}
			s.logActivity(ctx, actor, "site.import", "", "", "deny", errCode)
			return nil, fmt.Errorf("share link #%d: %w", idx+1, decErr)
		}
		payloads = append(payloads, payload)
	}

	var singleNameOverride string
	if strings.TrimSpace(in.NameOverride) != "" {
		if len(payloads) > 1 {
			return nil, fmt.Errorf("%w: name_override is only supported when importing a single share link", ErrInvalidInput)
		}
		cleanedName, nameErr := sanitizeShareSiteName(in.NameOverride)
		if nameErr != nil {
			return nil, nameErr
		}
		singleNameOverride = cleanedName
	}

	existingSites, err := s.store.ListSites(ctx, true)
	if err != nil {
		return nil, err
	}
	conflictMap := indexExistingSitesForConflict(existingSites)

	localProfiles, err := s.store.ListTrafficProfiles(ctx)
	if err != nil {
		return nil, err
	}

	result := &ImportSiteShareResult{
		Created: []*store.Site{},
		Updated: []*store.Site{},
		Skipped: []*store.Site{},
		Items:   make([]ImportSiteShareItemResult, 0, len(payloads)),
	}

	mutatedTopology := false
	changedSiteIDs := make([]string, 0, len(payloads))
	defer func() {
		if mutatedTopology {
			s.topologyWriteMu.Lock()
			affected := s.rebuildTopologySnapshotLocked(ctx, nil)
			s.topologyWriteMu.Unlock()
			s.invalidateAffectedTopologyBranches(ctx, affected)
		}
		for _, id := range changedSiteIDs {
			s.notifySiteChanged(id)
		}
	}()

	for idx, payload := range payloads {
		siteName := payload.Name
		if singleNameOverride != "" {
			siteName = singleNameOverride
		}

		targetGroupID := baseGroupID
		if in.PreserveGroupPath && len(payload.GroupPath) > 0 {
			if actor.Type == "mcp" && mcpPrincipal != nil && !s.canImportPreserveGroupPathForPrincipal(ctx, mcpPrincipal, payload.GroupPath, baseGroupID) {
				s.logActivity(ctx, actor, "site.import", "", "", "deny", "access_denied")
				return nil, ErrAccessDenied
			}
			resolvedGID, grpErr := s.ensureSiteGroupPathAs(ctx, actor, payload.GroupPath, baseGroupID)
			if grpErr != nil {
				return nil, grpErr
			}
			targetGroupID = resolvedGID
		}
		if actor.Type == "mcp" && mcpPrincipal != nil && mcpPrincipal.SiteScope == store.MCPSiteScopeGroups {
			if !s.isGroupAllowedForPrincipal(ctx, mcpPrincipal, targetGroupID) {
				s.logActivity(ctx, actor, "site.import", "", targetGroupID, "deny", "access_denied")
				return nil, ErrAccessDenied
			}
		}

		effectiveProxy := payload.ProxyURL
		switch in.ProxyMode {
		case ShareProxyClear:
			effectiveProxy = ""
		case ShareProxyOverride:
			effectiveProxy = overrideProxyNorm
		}
		proxyHasAuth := proxyURLHasAuth(effectiveProxy)

		key := siteConflictKey(payload.Endpoint, payload.Runtime)
		existing, hasExisting := conflictMap[key]

		if hasExisting && in.ConflictPolicy == ShareConflictSkipExisting {
			if actor.Type == "mcp" {
				if _, accessErr := s.IsSiteAccessibleToMCP(ctx, existing.ID); accessErr != nil {
					s.logActivity(ctx, actor, "site.import", existing.ID, "", "deny", "access_denied")
					return nil, ErrAccessDenied
				}
			}
			existingCopy := existing
			result.Skipped = append(result.Skipped, &existingCopy)
			result.Items = append(result.Items, ImportSiteShareItemResult{
				Index:  idx,
				Action: "skipped",
				Site:   &existingCopy,
			})
			s.logActivityWithDetails(ctx, actor, "site.import", existing.ID, "", "allow", "skipped", &store.ActivityDetails{
				Summary: "Skipped existing site during share link import",
				Params: map[string]any{
					"conflict_policy": in.ConflictPolicy,
					"endpoint":        payload.Endpoint,
					"runtime":         payload.Runtime,
				},
			})
			continue
		}

		if hasExisting && in.ConflictPolicy == ShareConflictUpdateExisting {
			if actor.Type == "mcp" {
				if _, accessErr := s.IsSiteAccessibleToMCP(ctx, existing.ID); accessErr != nil {
					s.logActivity(ctx, actor, "site.import", existing.ID, "", "deny", "access_denied")
					return nil, ErrAccessDenied
				}
			}
			if existing.ArchivedAt != nil && actor.Type == "mcp" {
				s.logActivity(ctx, actor, "site.import", existing.ID, "", "deny", "site_archived")
				return nil, ErrSiteArchived
			}

			siteProfile, siteProfileID := prepareImportedSiteTrafficProfile(localProfiles, payload.TrafficProfile, payload.PSKHex, existing.ID)
			deployedHash := payload.DeployedTrafficHash
			if deployedHash == "" {
				deployedHash = siteProfile.Hash
			}
			importedRelay, importedRelayID, relayErr := s.resolveImportedRelayPipeline(ctx, payload.RelayPipeline)
			if relayErr != nil {
				return nil, relayErr
			}

			updatedCandidate := existing
			updatedCandidate.GroupID = targetGroupID
			updatedCandidate.Name = siteName
			updatedCandidate.Runtime = payload.Runtime
			updatedCandidate.Endpoint = payload.Endpoint
			updatedCandidate.ProxyURL = effectiveProxy
			updatedCandidate.ProxyHasAuth = proxyHasAuth
			updatedCandidate.ProxySiteID = ""
			clearedSiteProxy := strings.TrimSpace(existing.ProxySiteID) != ""
			updatedCandidate.TLSVerify = payload.TLSVerify
			updatedCandidate.CACertPEM = payload.CACertPEM
			updatedCandidate.TLSFingerprint = payload.TLSFingerprint
			updatedCandidate.TLSJA3 = payload.TLSJA3
			updatedCandidate.CustomHeaders = payload.CustomHeaders
			updatedCandidate.CustomHeaderNames = carrier.SortedHeaderNames(payload.CustomHeaders)
			updatedCandidate.CustomQueryParams = payload.CustomQueryParams
			updatedCandidate.CustomQueryParamNames = carrier.SortedQueryParamNames(payload.CustomQueryParams)
			updatedCandidate.PSKHex = payload.PSKHex
			updatedCandidate.SiteBaseIDHex = payload.SiteBaseIDHex
			updatedCandidate.CredentialBound = true
			updatedCandidate.TrafficProfileID = siteProfileID
			updatedCandidate.TrafficProfile = &siteProfile
			updatedCandidate.TrafficProfileHash = siteProfile.Hash
			updatedCandidate.PendingTrafficHash = ""
			updatedCandidate.DeployedTrafficHash = deployedHash
			updatedCandidate.RelayPipelineID = importedRelayID
			updatedCandidate.RelayPipeline = importedRelay
			updatedCandidate.RelayVars = payload.RelayVars
			if payload.PreferredStreamMode != "" {
				updatedCandidate.PreferredStreamMode = payload.PreferredStreamMode
			}
			if len(payload.EnvTags) > 0 {
				updatedCandidate.EnvTags = payload.EnvTags
			}

			if sitePrivilegeConfigChanged(existing, updatedCandidate) {
				s.cleanupSitePrivilege(ctx, existing.ID, "site_imported_update")
			}
			unarchive := existing.ArchivedAt != nil
			s.topologyWriteMu.Lock()
			if err := s.store.UpdateSiteFromImport(ctx, updatedCandidate, unarchive); err != nil {
				s.topologyWriteMu.Unlock()
				return nil, err
			}
			mutatedTopology = true
			s.topologyWriteMu.Unlock()

			s.mu.Lock()
			delete(s.pluginClients, existing.ID)
			s.mu.Unlock()
			s.invalidateSiteCache(existing.ID, true)

			reloaded, getErr := s.store.GetSite(ctx, existing.ID)
			if getErr != nil {
				return nil, getErr
			}
			conflictMap[key] = *reloaded
			result.Updated = append(result.Updated, reloaded)
			if clearedSiteProxy {
				result.SiteProxyCleared = true
			}
			result.Items = append(result.Items, ImportSiteShareItemResult{
				Index:            idx,
				Action:           "updated",
				Site:             reloaded,
				SiteProxyCleared: clearedSiteProxy,
			})
			s.logActivityWithDetails(ctx, actor, "site.import", reloaded.ID, "", "allow", "ok", &store.ActivityDetails{
				Summary: "Updated existing site from share link",
				Params: map[string]any{
					"conflict_policy": in.ConflictPolicy,
					"proxy_mode":      in.ProxyMode,
				},
				Result: map[string]any{
					"action":               "updated",
					"site_id":              reloaded.ID,
					"endpoint":             reloaded.Endpoint,
					"runtime":              reloaded.Runtime,
					"traffic_profile_id":   reloaded.TrafficProfileID,
					"traffic_profile_hash": reloaded.TrafficProfileHash,
				},
			})
			changedSiteIDs = append(changedSiteIDs, reloaded.ID)
			continue
		}

		newSiteID := newID("site")
		siteProfile, siteProfileID := prepareImportedSiteTrafficProfile(localProfiles, payload.TrafficProfile, payload.PSKHex, newSiteID)
		deployedHash := payload.DeployedTrafficHash
		if deployedHash == "" {
			deployedHash = siteProfile.Hash
		}
		importedRelay, importedRelayID, relayErr := s.resolveImportedRelayPipeline(ctx, payload.RelayPipeline)
		if relayErr != nil {
			return nil, relayErr
		}

		newSite := store.Site{
			ID:                    newSiteID,
			GroupID:               targetGroupID,
			Name:                  siteName,
			Runtime:               payload.Runtime,
			Endpoint:              payload.Endpoint,
			ProxyURL:              effectiveProxy,
			ProxyHasAuth:          proxyHasAuth,
			TLSVerify:             payload.TLSVerify,
			CACertPEM:             payload.CACertPEM,
			TLSFingerprint:        payload.TLSFingerprint,
			TLSJA3:                payload.TLSJA3,
			CustomHeaders:         payload.CustomHeaders,
			CustomHeaderNames:     carrier.SortedHeaderNames(payload.CustomHeaders),
			CustomQueryParams:     payload.CustomQueryParams,
			CustomQueryParamNames: carrier.SortedQueryParamNames(payload.CustomQueryParams),
			PSKHex:                payload.PSKHex,
			SiteBaseIDHex:         payload.SiteBaseIDHex,
			CredentialRef:         "noone:site:" + newSiteID,
			CredentialBound:       true,
			PreferredStreamMode:   payload.PreferredStreamMode,
			EnvTags:               payload.EnvTags,
			CreatedAt:             nowRFC3339(),
			TrafficProfileID:      siteProfileID,
			TrafficProfile:        &siteProfile,
			TrafficProfileHash:    siteProfile.Hash,
			DeployedTrafficHash:   deployedHash,
			RelayPipelineID:       importedRelayID,
			RelayPipeline:         importedRelay,
			RelayVars:             payload.RelayVars,
		}
		s.topologyWriteMu.Lock()
		if err := s.store.CreateSite(ctx, newSite); err != nil {
			s.topologyWriteMu.Unlock()
			return nil, err
		}
		mutatedTopology = true
		s.topologyWriteMu.Unlock()
		reloaded, getErr := s.store.GetSite(ctx, newSite.ID)
		if getErr != nil {
			return nil, getErr
		}
		if actor.Type == "mcp" {
			s.autoBindMCPCreatedSite(ctx, reloaded.ID)
		}
		conflictMap[key] = *reloaded
		result.Created = append(result.Created, reloaded)
		result.Items = append(result.Items, ImportSiteShareItemResult{
			Index:  idx,
			Action: "created",
			Site:   reloaded,
		})
		s.logActivityWithDetails(ctx, actor, "site.import", reloaded.ID, "", "allow", "ok", &store.ActivityDetails{
			Summary: "Imported site from share link",
			Params: map[string]any{
				"conflict_policy": in.ConflictPolicy,
				"proxy_mode":      in.ProxyMode,
			},
			Result: map[string]any{
				"action":               "created",
				"site_id":              reloaded.ID,
				"endpoint":             reloaded.Endpoint,
				"runtime":              reloaded.Runtime,
				"traffic_profile_id":   reloaded.TrafficProfileID,
				"traffic_profile_hash": reloaded.TrafficProfileHash,
			},
		})
		changedSiteIDs = append(changedSiteIDs, reloaded.ID)
	}

	return result, nil
}

func (s *Service) resolveImportedRelayPipeline(ctx context.Context, shared *relay.PipelineSpec) (*relay.PipelineSpec, string, error) {
	if shared == nil {
		return nil, "", nil
	}
	norm := shared.WithHash()
	if norm.ID != "" {
		if existing, err := s.store.GetRelayPipeline(ctx, norm.ID); err == nil && existing != nil && existing.IsBuiltin && strings.EqualFold(existing.SpecHash, norm.SpecHash) {
			return existing, existing.ID, nil
		}
	}
	if matched, err := s.store.FindRelayPipelineByHash(ctx, norm.SpecHash); err == nil && matched != nil {
		return matched, matched.ID, nil
	}
	toCreate := norm
	toCreate.IsBuiltin = false
	toCreate.SiteCount = 0
	if strings.TrimSpace(toCreate.ID) == "" {
		toCreate.ID = newID("relay")
	} else if _, err := s.store.GetRelayPipeline(ctx, toCreate.ID); err == nil {
		toCreate.ID = newID("relay")
	}
	created, err := s.store.CreateRelayPipeline(ctx, toCreate)
	if err != nil {
		return nil, "", err
	}
	return created, created.ID, nil
}

func prepareImportedSiteTrafficProfile(localProfiles []store.TrafficProfileRecord, shared traffic.TrafficProfile, sitePSKHex, siteID string) (traffic.TrafficProfile, string) {
	profile := alignProfileWithSitePSK(shared, sitePSKHex)
	if matched := matchLocalTrafficProfile(localProfiles, profile.Hash, sitePSKHex); matched != nil {
		profile.ID = matched.ID
		profile.Name = matched.Name
		profile.Description = matched.Description
		profile.Builtin = matched.Builtin
		if strings.TrimSpace(matched.Password) != "" {
			profile.Password = matched.Password
		}
		if withHash, err := profile.WithHash(); err == nil {
			return withHash, matched.ID
		}
		return profile, matched.ID
	}
	// Detach from local builtin/custom profile IDs so local profile password rotations cannot overwrite imported site keys.
	detachedID := siteID + "-traffic"
	profile.ID = detachedID
	profile.Builtin = false
	if withHash, err := profile.WithHash(); err == nil {
		return withHash, detachedID
	}
	return profile, detachedID
}

func (s *Service) ensureSiteGroupPathAs(ctx context.Context, actor Actor, groupPath []string, fallbackGroupID string) (string, error) {
	if len(groupPath) == 0 {
		return fallbackGroupID, nil
	}
	var resolvedID string
	var createdIDs []string
	err := s.store.WithSiteGroupTx(ctx, func(tx *store.SiteGroupTx) error {
		groups, err := tx.List(ctx)
		if err != nil {
			return err
		}
		byID := make(map[string]store.SiteGroup, len(groups))
		for _, g := range groups {
			byID[g.ID] = g
		}

		var parentID *string
		for _, rawSeg := range groupPath {
			seg, normErr := normalizeGroupName(rawSeg)
			if normErr != nil {
				return normErr
			}
			var found *store.SiteGroup
			for i := range groups {
				g := &groups[i]
				if !g.IsDefault && groupParentEqual(g.ParentID, parentID) && strings.EqualFold(g.Name, seg) {
					found = g
					break
				}
			}
			if found != nil {
				curID := found.ID
				parentID = &curID
				resolvedID = curID
				continue
			}
			if err := validateGroupParent(byID, "", parentID); err != nil {
				return err
			}
			created := store.SiteGroup{
				ID:        newID("grp"),
				Name:      seg,
				ParentID:  parentID,
				SortOrder: 0,
				IsDefault: false,
				CreatedAt: nowRFC3339(),
			}
			if err := tx.Create(ctx, created); err != nil {
				return err
			}
			groups = append(groups, created)
			byID[created.ID] = created
			createdIDs = append(createdIDs, created.ID)
			curID := created.ID
			parentID = &curID
			resolvedID = curID
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, gid := range createdIDs {
		s.logActivity(ctx, actor, "group.create", "", gid, "allow", "ok")
	}
	if resolvedID == "" {
		return fallbackGroupID, nil
	}
	return resolvedID, nil
}
