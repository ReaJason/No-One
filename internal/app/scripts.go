package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"noone/internal/comm/traffic"
	"noone/internal/fsmanager"
	"noone/internal/javagen"
	"noone/internal/scriptgen"
	"noone/internal/store"
)

type PreviewScriptResult struct {
	DraftID                   string                     `json:"draft_id"`
	Script                    *scriptgen.GeneratedScript `json:"script"`
	PSKHex                    string                     `json:"-"`
	MatchedSiteID             string                     `json:"matched_site_id,omitempty"`
	MatchedSiteName           string                     `json:"matched_site_name,omitempty"`
	MatchedTrafficProfileID   string                     `json:"matched_traffic_profile_id,omitempty"`
	MatchedTrafficProfileHash string                     `json:"matched_traffic_profile_hash,omitempty"`
}

func (s *Service) PreviewScriptWithProfile(runtime, profile, draftID string) (*PreviewScriptResult, error) {
	return s.PreviewScriptWithOptions(context.Background(), runtime, profile, draftID, nil)
}

func (s *Service) PreviewScriptWithOptions(ctx context.Context, runtime, profile, draftID string, javaOpts *javagen.JavaOptions) (*PreviewScriptResult, error) {
	var tp *traffic.TrafficProfile
	if javaOpts != nil {
		tp = javaOpts.TrafficProfile
	}
	return s.PreviewScriptWithTrafficProfile(ctx, runtime, profile, draftID, javaOpts, tp)
}

func (s *Service) PreviewScriptWithTrafficProfile(ctx context.Context, runtime, profile, draftID string, javaOpts *javagen.JavaOptions, trafficProfile *traffic.TrafficProfile) (*PreviewScriptResult, error) {
	return s.PreviewScriptWithAllOptions(ctx, runtime, profile, draftID, javaOpts, nil, trafficProfile)
}

func (s *Service) PreviewScriptWithAllOptions(ctx context.Context, runtime, profile, draftID string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, trafficProfile *traffic.TrafficProfile) (*PreviewScriptResult, error) {
	rt := strings.TrimSpace(runtime)
	switch rt {
	case "java", "php", "dotnet", "nodejs", "asp":
	default:
		return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, rt)
	}
	resolvedDraftID := strings.TrimSpace(draftID)
	var (
		psk []byte
		err error
	)
	switch {
	case resolvedDraftID != "":
		psk, err = s.resolveDraftPSK(resolvedDraftID)
		if err != nil {
			return nil, err
		}
	case trafficProfile != nil:
		if strings.TrimSpace(trafficProfile.Password) != "" || strings.TrimSpace(trafficProfile.PSKHex) != "" {
			resolved, _, pskErr := trafficProfile.ResolvePSK()
			if pskErr != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidInput, pskErr)
			}
			psk = resolved
			resolvedDraftID = s.createDraftPSKFromBytes(psk)
		} else {
			resolvedDraftID, psk, err = s.createDraftPSK()
			if err != nil {
				return nil, err
			}
		}
	default:
		resolvedDraftID, psk, err = s.createDraftPSK()
		if err != nil {
			return nil, err
		}
	}
	hexStr := hex.EncodeToString(psk)
	var gen *scriptgen.GeneratedScript
	switch {
	case rt == "java" && javaOpts != nil:
		options := *javaOpts
		if trafficProfile != nil {
			options.TrafficProfile = trafficProfile
		} else if options.TrafficProfile == nil {
			defaultProfile := traffic.DefaultTrafficProfile()
			options.TrafficProfile = &defaultProfile
		}
		gen, err = scriptgen.GenerateWithOptions(ctx, rt, profile, hexStr, &options)
	case dotnetOpts != nil:
		gen, err = scriptgen.GenerateWithDotNetOptions(rt, profile, hexStr, dotnetOpts, trafficProfile)
	case trafficProfile != nil:
		gen, err = scriptgen.GenerateWithTrafficProfile(rt, profile, hexStr, trafficProfile)
	default:
		gen, err = scriptgen.GenerateWithProfile(rt, profile, hexStr)
	}
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	return &PreviewScriptResult{
		DraftID: resolvedDraftID,
		Script:  gen,
		PSKHex:  hexStr,
	}, nil
}

func wrapScriptGenError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, scriptgen.ErrInvalidInput) || errors.Is(err, javagen.ErrInvalidInput) {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return err
}

type GenerateScriptRequest struct {
	Runtime        string
	Profile        string
	JavaOptions    *javagen.JavaOptions
	DotNetOptions  *scriptgen.DotNetOptions
	TrafficProfile *traffic.TrafficProfile
}

func (s *Service) GenerateScript(ctx context.Context, siteID string) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, AdminActor(), siteID, GenerateScriptRequest{})
}

func (s *Service) GenerateScriptAs(ctx context.Context, actor Actor, siteID string) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, actor, siteID, GenerateScriptRequest{})
}

func (s *Service) GenerateScriptWithProfile(ctx context.Context, actor Actor, siteID, profile string) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, actor, siteID, GenerateScriptRequest{Profile: profile})
}

func (s *Service) GenerateScriptWithOptions(ctx context.Context, actor Actor, siteID, profile string, javaOpts *javagen.JavaOptions) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, actor, siteID, GenerateScriptRequest{Profile: profile, JavaOptions: javaOpts})
}

func (s *Service) GenerateScriptWithTrafficProfile(ctx context.Context, actor Actor, siteID, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, actor, siteID, GenerateScriptRequest{Profile: profile, JavaOptions: javaOpts, TrafficProfile: targetTrafficProfile})
}

func (s *Service) GenerateScriptWithRuntime(ctx context.Context, actor Actor, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, actor, siteID, GenerateScriptRequest{Runtime: runtime, Profile: profile, JavaOptions: javaOpts, TrafficProfile: targetTrafficProfile})
}

func (s *Service) GenerateScriptWithAllOptions(ctx context.Context, actor Actor, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.GenerateScriptWithRequest(ctx, actor, siteID, GenerateScriptRequest{Runtime: runtime, Profile: profile, JavaOptions: javaOpts, DotNetOptions: dotnetOpts, TrafficProfile: targetTrafficProfile})
}

func (s *Service) GenerateScriptWithRequest(ctx context.Context, actor Actor, siteID string, req GenerateScriptRequest) (*scriptgen.GeneratedScript, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if actor.Type == "mcp" && site.ArchivedAt != nil {
		s.logActivity(ctx, actor, "site.generate_script", site.ID, "", "deny", "site_archived")
		return nil, ErrSiteArchived
	}
	trafficProfile, profileErr := s.resolveSiteScriptTrafficProfile(ctx, site.ID, req.TrafficProfile)
	if profileErr != nil {
		return nil, profileErr
	}
	var psk []byte
	if req.TrafficProfile != nil {
		if resolved, _, pskErr := trafficProfile.ResolvePSK(); pskErr == nil {
			psk = resolved
		}
	}
	if len(psk) == 0 {
		psk, err = decodeSitePSK(site)
		if err != nil {
			return nil, ErrCredentialMissing
		}
	}
	runtimeOverride := req.Runtime
	runtime := site.Runtime
	if strings.TrimSpace(runtimeOverride) != "" {
		runtime = strings.ToLower(strings.TrimSpace(runtimeOverride))
		switch runtime {
		case "java", "php", "dotnet", "nodejs", "asp":
		default:
			return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, runtimeOverride)
		}
		if runtime != site.Runtime && !isTunnelCapableRuntime(runtime) {
			s.topologyWriteMu.Lock()
			refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID)
			s.topologyWriteMu.Unlock()
			if refErr != nil {
				return nil, refErr
			}
		}
	}
	var gen *scriptgen.GeneratedScript
	if runtime == "java" && req.JavaOptions != nil {
		options := *req.JavaOptions
		options.TrafficProfile = trafficProfile
		gen, err = scriptgen.GenerateWithOptions(ctx, runtime, req.Profile, hex.EncodeToString(psk), &options)
		if err == nil {
			s.preserveExistingUserAgentPatch(site.ID, &options, gen)
		}
	} else {
		gen, err = scriptgen.GenerateWithDotNetOptions(runtime, req.Profile, hex.EncodeToString(psk), req.DotNetOptions, trafficProfile)
	}
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	if runtimeOverride != "" && runtime != site.Runtime {
		if _, err := s.UpdateSiteAs(ctx, actor, site.ID, UpdateSiteInput{Runtime: &runtime}); err != nil {
			return nil, err
		}
	}
	gen.TrafficProfile = trafficProfile
	gen.TrafficProfileID = trafficProfile.ID
	gen.TrafficProfileHash = trafficProfile.Hash
	if trafficProfile.Hash != "" {
		if err := s.store.UpdateSitePendingTrafficHash(ctx, site.ID, trafficProfile.Hash); err != nil {
			return nil, err
		}
	}
	s.logActivity(ctx, actor, "site.generate_script", site.ID, "", "allow", "ok")
	return gen, nil
}

func (s *Service) ConfirmDeployment(ctx context.Context, actor Actor, siteID, hash string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if actor.Type == "mcp" && site.ArchivedAt != nil {
		s.logActivity(ctx, actor, "site.deployment.confirm", siteID, "", "deny", "site_archived")
		return nil, ErrSiteArchived
	}
	hash = strings.TrimSpace(hash)
	if hash == "" {
		s.logActivity(ctx, actor, "site.deployment.confirm", siteID, "", "deny", "traffic_profile_hash_required")
		return nil, fmt.Errorf("%w: traffic profile hash is required", ErrInvalidInput)
	}
	if err := s.store.ConfirmSiteDeployment(ctx, siteID, hash); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.logActivity(ctx, actor, "site.deployment.confirm", siteID, "", "deny", "deployment_hash_mismatch")
			return nil, fmt.Errorf("%w: deployment hash does not match pending or active profile", ErrInvalidInput)
		}
		return nil, err
	}
	s.invalidateSiteCache(siteID, false)
	s.logActivityWithDetails(ctx, actor, "site.deployment.confirm", siteID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Confirmed deployment of traffic profile",
		Params:  map[string]any{"traffic_profile_hash": hash},
		Result:  map[string]any{"deployed_traffic_hash": hash},
	})
	return s.store.GetSite(ctx, site.ID)
}

func (s *Service) preserveExistingUserAgentPatch(siteID string, javaOpts *javagen.JavaOptions, gen *scriptgen.GeneratedScript) {
	if javaOpts == nil || javaOpts.TrafficMatch == nil || gen == nil || gen.ConnectionPatch == nil || len(gen.ConnectionPatch.SuggestedHeaders) == 0 {
		return
	}
	if javaOpts.TrafficProfile != nil && len(javaOpts.TrafficProfile.Request.Match) > 0 {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(javaOpts.TrafficMatch.Mode), "header") {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(javaOpts.TrafficMatch.Name), "User-Agent") {
		return
	}
	existingHeaders, err := s.GetSiteCustomHeaders(context.Background(), siteID)
	if err != nil || len(existingHeaders) == 0 {
		return
	}
	var existingUA string
	for k, v := range existingHeaders {
		if strings.EqualFold(strings.TrimSpace(k), "User-Agent") {
			existingUA = strings.TrimSpace(v)
			break
		}
	}
	if !scriptgen.PreservesExistingUserAgentForGate(existingUA, javaOpts.TrafficMatch.Value) {
		return
	}
	for k := range gen.ConnectionPatch.SuggestedHeaders {
		if strings.EqualFold(strings.TrimSpace(k), "User-Agent") {
			gen.ConnectionPatch.SuggestedHeaders[k] = existingUA
			return
		}
	}
}

func (s *Service) resolveSiteScriptTrafficProfile(ctx context.Context, siteID string, override *traffic.TrafficProfile) (*traffic.TrafficProfile, error) {
	if override != nil {
		withHash, err := override.WithHash()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		return &withHash, nil
	}
	return s.GetSiteTrafficProfile(ctx, siteID)
}

type DownloadedArtifact struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"`
	Content     string `json:"content"`
	LocalPath   string `json:"local_path"`
	SizeBytes   int    `json:"size_bytes"`
	SHA256      string `json:"sha256"`
}

type DownloadedScript struct {
	SiteID    string                     `json:"site_id"`
	LocalPath string                     `json:"local_path"`
	SizeBytes int                        `json:"size_bytes"`
	Artifacts []DownloadedArtifact       `json:"artifacts,omitempty"`
	Script    *scriptgen.GeneratedScript `json:"script"`
}

// DownloadScriptToWorkspaceWithOptions generates the site's script or Java CLI artifact(s) and writes them atomically (0600).
func (s *Service) DownloadScriptToWorkspaceWithOptions(ctx context.Context, actor Actor, siteID, saveAs, profile string, javaOpts *javagen.JavaOptions) (*DownloadedScript, error) {
	return s.DownloadScriptToWorkspaceWithTrafficProfile(ctx, actor, siteID, saveAs, profile, javaOpts, nil)
}

// DownloadScriptToWorkspaceWithTrafficProfile generates the site's script for an optional target traffic profile without mutating the site's active traffic profile.
func (s *Service) DownloadScriptToWorkspaceWithTrafficProfile(ctx context.Context, actor Actor, siteID, saveAs, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*DownloadedScript, error) {
	return s.DownloadScriptToWorkspaceWithAllOptions(ctx, actor, siteID, saveAs, profile, javaOpts, nil, targetTrafficProfile)
}

func (s *Service) DownloadScriptToWorkspaceWithAllOptions(ctx context.Context, actor Actor, siteID, saveAs, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*DownloadedScript, error) {
	gen, err := s.GenerateScriptWithAllOptions(ctx, actor, siteID, "", profile, javaOpts, dotnetOpts, targetTrafficProfile)
	if err != nil {
		return nil, err
	}
	scriptsDir := filepath.Join(s.downloadsDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o700); err != nil {
		return nil, err
	}
	dl, auditPath, err := writeGeneratedArtifactsToWorkspace(scriptsDir, siteID, saveAs, gen)
	if err != nil {
		if auditPath != "" {
			s.logActivity(ctx, actor, "site.download_script", siteID, sanitizePath(auditPath), "deny", errorCodeOf(err))
		}
		return nil, err
	}
	s.logActivity(ctx, actor, "site.download_script", siteID, sanitizePath(auditPath), "allow", "ok")
	return dl, nil
}

type decodedArtifact struct {
	meta     scriptgen.ScriptArtifact
	filename string
	data     []byte
}

func decodeArtifactBytes(art scriptgen.ScriptArtifact) ([]byte, error) {
	enc := strings.ToLower(strings.TrimSpace(art.Encoding))
	switch enc {
	case "", "utf8":
		return []byte(art.Content), nil
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(art.Content)
		if err != nil {
			return nil, fmt.Errorf("%w: decode base64 artifact %q: %w", javagen.ErrIntegrity, art.Filename, err)
		}
		return decoded, nil
	default:
		return nil, fmt.Errorf("%w: unsupported artifact encoding %q for %q", javagen.ErrIntegrity, art.Encoding, art.Filename)
	}
}

func sanitizeArtifactFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." || filepath.Base(trimmed) != trimmed || strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("%w: invalid artifact filename %q", javagen.ErrIntegrity, name)
	}
	return trimmed, nil
}

func writeFileAtomic(dest string, data []byte) error {
	const perm = 0o600
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(dest)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func bundleArtifactsZip(items []decodedArtifact) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, item := range items {
		w, err := zw.Create(item.filename)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err := w.Write(item.data); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeGeneratedArtifactsToWorkspace(scriptsDir, siteID, saveAs string, gen *scriptgen.GeneratedScript) (*DownloadedScript, string, error) {
	relPath := strings.TrimSpace(saveAs)
	if relPath == "" {
		relPath = filepath.Join(siteID, gen.Filename)
	}
	if filepath.IsAbs(relPath) {
		return nil, relPath, &fsmanager.Error{Code: "permission_denied", Message: "save_as must be a relative path inside workspace downloads/scripts directory"}
	}
	safeDest, err := fsmanager.EnsureWithinLocalDir(scriptsDir, relPath)
	if err != nil {
		return nil, relPath, err
	}

	if len(gen.Artifacts) == 0 {
		contentBytes := []byte(gen.Content)
		if err := writeFileAtomic(safeDest, contentBytes); err != nil {
			return nil, "", err
		}
		return &DownloadedScript{
			SiteID:    siteID,
			LocalPath: safeDest,
			SizeBytes: len(contentBytes),
			Script:    gen,
		}, relPath, nil
	}

	decoded := make([]decodedArtifact, 0, len(gen.Artifacts))
	seenNames := make(map[string]struct{}, len(gen.Artifacts))
	for _, art := range gen.Artifacts {
		cleanName, err := sanitizeArtifactFilename(art.Filename)
		if err != nil {
			return nil, "", err
		}
		if _, dup := seenNames[cleanName]; dup {
			return nil, "", fmt.Errorf("%w: duplicate artifact filename %q", javagen.ErrIntegrity, cleanName)
		}
		seenNames[cleanName] = struct{}{}
		raw, err := decodeArtifactBytes(art)
		if err != nil {
			return nil, "", err
		}
		decoded = append(decoded, decodedArtifact{
			meta:     art,
			filename: cleanName,
			data:     raw,
		})
	}

	if len(decoded) == 1 {
		item := decoded[0]
		if err := writeFileAtomic(safeDest, item.data); err != nil {
			return nil, "", err
		}
		return &DownloadedScript{
			SiteID:    siteID,
			LocalPath: safeDest,
			SizeBytes: len(item.data),
			Artifacts: []DownloadedArtifact{{
				Filename:    item.filename,
				ContentType: item.meta.ContentType,
				Encoding:    item.meta.Encoding,
				Content:     item.meta.Content,
				LocalPath:   safeDest,
				SizeBytes:   len(item.data),
				SHA256:      item.meta.SHA256,
			}},
			Script: gen,
		}, relPath, nil
	}

	if strings.HasSuffix(strings.ToLower(relPath), ".zip") {
		zipBytes, err := bundleArtifactsZip(decoded)
		if err != nil {
			return nil, "", err
		}
		if err := writeFileAtomic(safeDest, zipBytes); err != nil {
			return nil, "", err
		}
		entries := make([]DownloadedArtifact, len(decoded))
		for i, item := range decoded {
			entries[i] = DownloadedArtifact{
				Filename:    item.filename,
				ContentType: item.meta.ContentType,
				Encoding:    item.meta.Encoding,
				Content:     item.meta.Content,
				LocalPath:   safeDest,
				SizeBytes:   len(item.data),
				SHA256:      item.meta.SHA256,
			}
		}
		return &DownloadedScript{
			SiteID:    siteID,
			LocalPath: safeDest,
			SizeBytes: len(zipBytes),
			Artifacts: entries,
			Script:    gen,
		}, relPath, nil
	}

	baseRelDir := siteID
	if strings.TrimSpace(saveAs) != "" {
		baseRelDir = filepath.Dir(relPath)
	}
	destPaths := make([]string, len(decoded))
	usedPaths := make(map[string]struct{}, len(decoded))
	for i, item := range decoded {
		var dest string
		if i == 0 && strings.TrimSpace(saveAs) != "" {
			dest = safeDest
		} else {
			itemRel := filepath.Join(baseRelDir, item.filename)
			resolved, err := fsmanager.EnsureWithinLocalDir(scriptsDir, itemRel)
			if err != nil {
				return nil, itemRel, err
			}
			dest = resolved
		}
		if _, dup := usedPaths[dest]; dup {
			return nil, "", fmt.Errorf("%w: artifact destination collision for %q", ErrInvalidInput, item.filename)
		}
		usedPaths[dest] = struct{}{}
		destPaths[i] = dest
	}

	written := make([]DownloadedArtifact, len(decoded))
	for i, item := range decoded {
		if err := writeFileAtomic(destPaths[i], item.data); err != nil {
			return nil, "", err
		}
		written[i] = DownloadedArtifact{
			Filename:    item.filename,
			ContentType: item.meta.ContentType,
			Encoding:    item.meta.Encoding,
			Content:     item.meta.Content,
			LocalPath:   destPaths[i],
			SizeBytes:   len(item.data),
			SHA256:      item.meta.SHA256,
		}
	}
	return &DownloadedScript{
		SiteID:    siteID,
		LocalPath: written[0].LocalPath,
		SizeBytes: written[0].SizeBytes,
		Artifacts: written,
		Script:    gen,
	}, relPath, nil
}

// RotateSiteKey generates a new 32-byte PSK, persists it in the secret store, and returns the updated script.
func (s *Service) RotateSiteKey(ctx context.Context, siteID string) (*scriptgen.GeneratedScript, error) {
	return s.RotateSiteKeyWithProfile(ctx, siteID, "")
}

func (s *Service) RotateSiteKeyWithProfile(ctx context.Context, siteID, profile string) (*scriptgen.GeneratedScript, error) {
	return s.RotateSiteKeyWithOptions(ctx, siteID, profile, nil)
}

func (s *Service) RotateSiteKeyWithOptions(ctx context.Context, siteID, profile string, javaOpts *javagen.JavaOptions) (*scriptgen.GeneratedScript, error) {
	return s.RotateSiteKeyWithTrafficProfile(ctx, siteID, profile, javaOpts, nil)
}

func (s *Service) RotateSiteKeyWithTrafficProfile(ctx context.Context, siteID, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.rotateSiteKeyWithRuntime(ctx, siteID, "", profile, javaOpts, nil, targetTrafficProfile)
}

func (s *Service) RotateSiteKeyWithRuntime(ctx context.Context, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.rotateSiteKeyWithRuntime(ctx, siteID, runtime, profile, javaOpts, nil, targetTrafficProfile)
}

func (s *Service) RotateSiteKeyWithAllOptions(ctx context.Context, siteID, runtime, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	return s.rotateSiteKeyWithRuntime(ctx, siteID, runtime, profile, javaOpts, dotnetOpts, targetTrafficProfile)
}

func (s *Service) rotateSiteKeyWithRuntime(ctx context.Context, siteID, runtimeOverride, profile string, javaOpts *javagen.JavaOptions, dotnetOpts *scriptgen.DotNetOptions, targetTrafficProfile *traffic.TrafficProfile) (*scriptgen.GeneratedScript, error) {
	s.rotateMu.Lock()
	defer s.rotateMu.Unlock()
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	oldPSK, err := decodeSitePSK(site)
	if err != nil {
		return nil, ErrCredentialMissing
	}
	oldPSKHex := hex.EncodeToString(oldPSK)
	psk, err := generatePSK()
	if err != nil {
		return nil, err
	}
	newPSKHex := hex.EncodeToString(psk)
	trafficProfile, profileErr := s.resolveSiteScriptTrafficProfile(ctx, site.ID, targetTrafficProfile)
	if profileErr != nil {
		return nil, profileErr
	}
	runtime := site.Runtime
	if strings.TrimSpace(runtimeOverride) != "" {
		runtime = strings.ToLower(strings.TrimSpace(runtimeOverride))
		switch runtime {
		case "java", "php", "dotnet", "nodejs", "asp":
		default:
			return nil, fmt.Errorf("%w: unsupported runtime %q", ErrInvalidInput, runtimeOverride)
		}
		if runtime != site.Runtime && !isTunnelCapableRuntime(runtime) {
			s.topologyWriteMu.Lock()
			refErr := s.checkSiteInUseAsProxyLocked(ctx, site.ID)
			s.topologyWriteMu.Unlock()
			if refErr != nil {
				return nil, refErr
			}
		}
	}
	var gen *scriptgen.GeneratedScript
	if runtime == "java" && javaOpts != nil {
		options := *javaOpts
		options.TrafficProfile = trafficProfile
		gen, err = scriptgen.GenerateWithOptions(ctx, runtime, profile, newPSKHex, &options)
		if err == nil {
			s.preserveExistingUserAgentPatch(site.ID, &options, gen)
		}
	} else {
		gen, err = scriptgen.GenerateWithDotNetOptions(runtime, profile, newPSKHex, dotnetOpts, trafficProfile)
	}
	if err != nil {
		return nil, wrapScriptGenError(err)
	}
	s.cleanupSitePrivilege(ctx, site.ID, "site_key_rotated")
	s.cleanupSiteDatabase(ctx, site.ID)

	s.topologyWriteMu.Lock()
	if err := s.store.UpdateSitePSKHex(ctx, site.ID, newPSKHex); err != nil {
		s.topologyWriteMu.Unlock()
		return nil, err
	}
	rollback := func(cause error, boundChanged, runtimeChanged, pendingChanged bool) error {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var rollbackErrs []error
		if err := s.store.UpdateSitePSKHex(rollbackCtx, site.ID, oldPSKHex); err != nil {
			rollbackErrs = append(rollbackErrs, fmt.Errorf("restore site credential: %w", err))
		}
		if pendingChanged {
			if err := s.store.UpdateSitePendingTrafficHash(rollbackCtx, site.ID, site.PendingTrafficHash); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore pending traffic hash: %w", err))
			}
		}
		if runtimeChanged {
			if err := s.store.UpdateSiteRuntime(rollbackCtx, site.ID, site.Runtime); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore site runtime: %w", err))
			}
		}
		if boundChanged {
			if err := s.store.SetSiteCredentialBound(rollbackCtx, site.ID, site.CredentialBound); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore credential binding: %w", err))
			}
		}
		_ = s.rebuildTopologySnapshotLocked(rollbackCtx, nil)
		s.topologyWriteMu.Unlock()
		s.invalidateSiteCache(site.ID, false)
		if len(rollbackErrs) == 0 {
			return cause
		}
		return errors.Join(append([]error{cause}, rollbackErrs...)...)
	}
	if err := s.store.SetSiteCredentialBound(ctx, site.ID, true); err != nil {
		return nil, rollback(err, true, false, false)
	}
	if runtimeOverride != "" && runtime != site.Runtime {
		if err := s.store.UpdateSiteRuntime(ctx, site.ID, runtime); err != nil {
			return nil, rollback(err, true, true, false)
		}
	}
	gen.TrafficProfile = trafficProfile
	gen.TrafficProfileID = trafficProfile.ID
	gen.TrafficProfileHash = trafficProfile.Hash
	if err := s.store.UpdateSitePendingTrafficHash(ctx, site.ID, trafficProfile.Hash); err != nil {
		return nil, rollback(err, true, runtimeOverride != "" && runtime != site.Runtime, true)
	}
	affected := s.rebuildTopologySnapshotLocked(ctx, nil)
	s.topologyWriteMu.Unlock()

	s.mu.Lock()
	delete(s.pluginClients, site.ID)
	s.mu.Unlock()
	s.invalidateSiteCache(site.ID, true)
	s.invalidateAffectedTopologyBranches(ctx, affected)
	s.logActivityWithDetails(ctx, AdminActor(), "site.rotate_key", site.ID, "", "allow", "ok", &store.ActivityDetails{
		Summary: "Rotated site PSK and regenerated connector script",
		Params: map[string]any{
			"runtime":            runtime,
			"profile":            profile,
			"traffic_profile_id": trafficProfile.ID,
			"credential_ref":     site.CredentialRef,
		},
		AuthScope: &store.ActivityAuthScope{
			RequiredScope: "admin:key_rotate",
		},
		Result: map[string]any{
			"script_filename":      gen.Filename,
			"traffic_profile_id":   gen.TrafficProfileID,
			"traffic_profile_hash": gen.TrafficProfileHash,
			"credential_bound":     true,
		},
		HighRisk: true,
	})
	s.notifySiteChanged(site.ID)
	return gen, nil
}
