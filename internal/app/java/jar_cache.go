package java

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/store"
)

const (
	MemoryJarSentinelPath = ":memory:"
	memoryJarSentinelPath = MemoryJarSentinelPath
	maxJarParentWalkDepth = 16
)

type hostJarGraphEntry struct {
	jarID        string
	mode         string
	path         string
	sha256       string
	parentJarIDs []string
}

func parseJarParentIDsFromMap(entry map[string]any) []string {
	var list []string
	switch raw := entry["parent_jar_ids"].(type) {
	case []any:
		for _, item := range raw {
			if s := strings.TrimSpace(ntlv.ScalarString(item)); s != "" {
				list = append(list, s)
			}
		}
	case []string:
		list = append(list, raw...)
	default:
		if s := strings.TrimSpace(ntlv.ScalarString(raw)); s != "" {
			list = append(list, s)
		}
	}
	return javaexec.SplitJarIDRefs(ntlv.ScalarString(entry["parent_jar_id"]), list)
}

func (s *Service) LookupLoadedJarBytes(siteID, jarID string) ([]byte, string) {
	return s.h.LookupLoadedJarBytes(siteID, jarID)
}

func (s *Service) LookupLoadedJarSHA(siteID, jarID string) string {
	return s.h.LookupLoadedJarSHA(siteID, jarID)
}

func (s *Service) LookupCachedJarForDB(siteID, jarID string) (diskPath string, rawBytes []byte, sha string, found bool) {
	return s.h.LookupCachedJarForDB(siteID, jarID)
}

func (s *Service) RememberLoadedJarMeta(site *store.Site, keys envelope.DerivedKeys, jarID, sha, diskPath string, parentJarIDs []string) {
	if jarID == "" {
		return
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.h.RememberLoadedJarMeta(site, kh, jarID, sha, diskPath, parentJarIDs)
}

func (s *Service) RememberLoadedJarBytes(site *store.Site, keys envelope.DerivedKeys, jarID string, raw []byte, sha string) {
	s.RememberLoadedJarBytesWithSource(site, keys, jarID, raw, sha, "", nil)
}

func (s *Service) RememberLoadedJarBytesWithSource(site *store.Site, keys envelope.DerivedKeys, jarID string, raw []byte, sha, sourcePath string, parentJarIDs []string) {
	if jarID == "" || len(raw) == 0 || len(raw) > javaexec.MaxJARMemoryBytes {
		return
	}
	kh := hex.EncodeToString(keys.Magic[:])
	s.h.RememberLoadedJarBytesWithSource(site, kh, jarID, raw, sha, sourcePath, parentJarIDs)
}

func (s *Service) ForgetLoadedJarBytes(siteID, jarID string) {
	s.h.ForgetLoadedJar(siteID, jarID)
}

func (s *Service) CheckCachedDiskJarAllowedRoots(siteID, jarID string, allowedRoots []string) error {
	if len(allowedRoots) == 0 || siteID == "" || strings.TrimSpace(jarID) == "" {
		return nil
	}
	nodes := s.h.SnapshotCachedJarNodes(siteID)
	if len(nodes) == 0 {
		return nil
	}
	visited := make(map[string]bool)
	var walk func(id string, depth int) error
	walk = func(id string, depth int) error {
		id = strings.TrimSpace(id)
		if id == "" || visited[id] {
			return nil
		}
		if depth > maxJarParentWalkDepth {
			return &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: parent JAR chain depth exceeds limit"}
		}
		visited[id] = true
		node := nodes[id]
		if node.DiskPath != "" && node.DiskPath != memoryJarSentinelPath {
			if err := javaexec.CheckAllowedRoots(node.DiskPath, allowedRoots); err != nil {
				return err
			}
		}
		for _, pid := range node.ParentJarIDs {
			if err := walk(pid, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(jarID, 0)
}

func (s *Service) IsKnownAllowedJarHandle(siteID, jarID string, allowedRoots []string) bool {
	if len(allowedRoots) == 0 {
		return true
	}
	if siteID == "" || strings.TrimSpace(jarID) == "" {
		return false
	}
	nodes := s.h.SnapshotCachedJarNodes(siteID)
	if len(nodes) == 0 {
		return false
	}
	visited := make(map[string]bool)
	var walk func(id string, depth int) bool
	walk = func(id string, depth int) bool {
		id = strings.TrimSpace(id)
		if id == "" {
			return false
		}
		if visited[id] {
			return true
		}
		if depth > maxJarParentWalkDepth {
			return false
		}
		visited[id] = true
		node, ok := nodes[id]
		if !ok || !node.HasMeta || node.DiskPath == "" {
			return false
		}
		if node.DiskPath != memoryJarSentinelPath {
			if err := javaexec.CheckAllowedRoots(node.DiskPath, allowedRoots); err != nil {
				return false
			}
		}
		for _, pid := range node.ParentJarIDs {
			if !walk(pid, depth+1) {
				return false
			}
		}
		return true
	}
	return walk(jarID, 0)
}

func (s *Service) refreshLoadedJarGraphFromList(site *store.Site, keys envelope.DerivedKeys, rawList []any) map[string]hostJarGraphEntry {
	graph := make(map[string]hostJarGraphEntry, len(rawList))
	for _, item := range rawList {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		jid := strings.TrimSpace(ntlv.ScalarString(entry["jar_id"]))
		if jid == "" {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(entry["mode"])))
		jarPath := strings.TrimSpace(ntlv.ScalarString(entry["path"]))
		sha := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(entry["sha256"])))
		parentIDs := parseJarParentIDsFromMap(entry)
		graph[jid] = hostJarGraphEntry{
			jarID:        jid,
			mode:         mode,
			path:         jarPath,
			sha256:       sha,
			parentJarIDs: parentIDs,
		}
		sourceMarker := memoryJarSentinelPath
		if mode == "disk" {
			sourceMarker = jarPath
		}
		s.RememberLoadedJarMeta(site, keys, jid, sha, sourceMarker, parentIDs)
	}
	return graph
}

func (s *Service) checkJarGraphAllowedRoots(siteID, jarID string, graph map[string]hostJarGraphEntry, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	visited := make(map[string]bool)
	var walk func(id string, depth int) error
	walk = func(id string, depth int) error {
		id = strings.TrimSpace(id)
		if id == "" || visited[id] {
			return nil
		}
		if depth > maxJarParentWalkDepth {
			return &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: parent JAR chain depth exceeds limit"}
		}
		visited[id] = true
		if info, ok := graph[id]; ok {
			if info.mode == "disk" {
				if err := javaexec.CheckAllowedRoots(info.path, allowedRoots); err != nil {
					return err
				}
			}
			for _, pid := range info.parentJarIDs {
				if err := walk(pid, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		node := s.h.LookupCachedJarNode(siteID, id)
		if node.DiskPath != "" && node.DiskPath != memoryJarSentinelPath {
			if err := javaexec.CheckAllowedRoots(node.DiskPath, allowedRoots); err != nil {
				return err
			}
		} else if !node.HasMeta && node.DiskPath == "" {
			return &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: unable to verify ancestor JAR handle " + id}
		}
		for _, pid := range node.ParentJarIDs {
			if err := walk(pid, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(jarID, 0)
}

func (s *Service) LookupParentJarSHAFromHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
	allowedRoots []string,
) (string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return "", &javaexec.Error{Code: "invalid_argument", Message: "parent.jar_id is required"}
	}
	layerArgs := map[string]any{"action": []byte("list_jars")}
	ApplyAllowedRootsArg(layerArgs, allowedRoots)
	resp, err := s.InvokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 15000)
	if err != nil {
		return "", err
	}
	m := NTLVStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		return "", &javaexec.Error{
			Code:    hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "jar_inspect_failed"),
			Message: hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"], "failed to inspect loaded JAR handles"),
		}
	}
	rawList, _ := resp.Data["jars"].([]any)
	graph := s.refreshLoadedJarGraphFromList(site, keys, rawList)
	info, ok := graph[trimmed]
	if !ok {
		return "", &javaexec.Error{Code: "handle_not_found", Message: "JAR handle not found on host: " + trimmed}
	}
	if len(allowedRoots) > 0 {
		if cerr := s.checkJarGraphAllowedRoots(site.ID, trimmed, graph, allowedRoots); cerr != nil {
			return "", cerr
		}
	}
	return info.sha256, nil
}

func (s *Service) ResolveParentJarSHAForSite(ctx context.Context, siteID, jarID string, allowedRoots []string) (string, error) {
	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.PingTimeout())
	if err != nil {
		return "", err
	}
	defer call.Cancel()
	return s.LookupParentJarSHAFromHost(call.Ctx, call.Site, call.Keys, call.Sess, jarID, allowedRoots)
}

func (s *Service) FetchOrLookupLoadedJarForCompile(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	jarID string,
	allowedRoots []string,
) ([]byte, string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return nil, "", nil
	}
	if err := s.CheckCachedDiskJarAllowedRoots(site.ID, trimmed, allowedRoots); err != nil {
		return nil, "", err
	}
	if len(allowedRoots) > 0 && !s.IsKnownAllowedJarHandle(site.ID, trimmed, allowedRoots) {
		if _, err := s.LookupParentJarSHAFromHost(ctx, site, keys, pc, trimmed, allowedRoots); err != nil {
			return nil, "", err
		}
	}
	if raw, sha := s.LookupLoadedJarBytes(site.ID, trimmed); len(raw) > 0 {
		return raw, sha, nil
	}
	return s.exportLoadedJarFromHost(ctx, site, keys, pc, trimmed, allowedRoots)
}

func (s *Service) exportLoadedJarFromHost(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	trimmed string,
	allowedRoots []string,
) ([]byte, string, error) {
	expectedCachedSHA := strings.ToLower(strings.TrimSpace(s.LookupLoadedJarSHA(site.ID, trimmed)))
	var assembled bytes.Buffer
	offset := 0
	var sha string
	for {
		layerArgs := map[string]any{
			"action":    []byte("export_classpath_jar"),
			"jar_id":    []byte(trimmed),
			"offset":    []byte(strconv.Itoa(offset)),
			"max_bytes": []byte(strconv.Itoa(javaexec.JARChunkBytes)),
		}
		ApplyAllowedRootsArg(layerArgs, allowedRoots)
		resp, err := s.InvokeJavaExecHostLayer(ctx, site, keys, pc, javaexec.JARHostLayerID, javaexec.JARPluginVer, layerArgs, 20000)
		if err != nil {
			return nil, "", err
		}
		m := NTLVStringMap(resp.Data)
		if !resp.OK || m["ok"] == "0" {
			return nil, "", &javaexec.Error{
				Code:    hostdeps.FirstNonEmpty(resp.ErrorCode, m["error_code"], "handle_not_found"),
				Message: hostdeps.FirstNonEmpty(resp.ErrorMessage, m["error_message"], "failed to export JAR classpath"),
			}
		}
		if sVal := strings.TrimSpace(m["sha256"]); sVal != "" {
			sha = strings.ToLower(sVal)
		}
		chunk, _ := resp.Data["chunk"].([]byte)
		if len(chunk) > 0 {
			if assembled.Len()+len(chunk) > javaexec.MaxJARMemoryBytes {
				return nil, "", &javaexec.Error{Code: "payload_too_large", Message: "exported JAR exceeds 16 MiB local ECJ classpath limit"}
			}
			assembled.Write(chunk)
			offset += len(chunk)
		}
		if m["eof"] == "1" || len(chunk) == 0 {
			break
		}
	}
	out := assembled.Bytes()
	actualSHA := javaexec.SHA256Hex(out)
	if sha != "" && actualSHA != sha {
		return nil, "", &javaexec.Error{
			Code:    "jar_digest_mismatch",
			Message: fmt.Sprintf("exported JAR sha256 mismatch (expected %s, got %s)", sha, actualSHA),
		}
	}
	if expectedCachedSHA != "" && actualSHA != expectedCachedSHA {
		return nil, "", &javaexec.Error{
			Code:    "jar_digest_mismatch",
			Message: fmt.Sprintf("exported JAR sha256 mismatch against loaded handle (expected %s, got %s)", expectedCachedSHA, actualSHA),
		}
	}
	if sha == "" {
		sha = actualSHA
	}
	if len(out) > 0 {
		s.RememberLoadedJarBytes(site, keys, trimmed, out, sha)
	}
	return out, sha, nil
}

func (s *Service) ResolveLoadedJarForCompile(ctx context.Context, siteID, jarID string, allowedRoots []string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(jarID)
	if trimmed == "" {
		return nil, "", nil
	}
	if err := s.CheckCachedDiskJarAllowedRoots(siteID, trimmed, allowedRoots); err != nil {
		return nil, "", err
	}
	if len(allowedRoots) == 0 {
		if raw, sha := s.LookupLoadedJarBytes(siteID, trimmed); len(raw) > 0 {
			return raw, sha, nil
		}
	} else if s.IsKnownAllowedJarHandle(siteID, trimmed, allowedRoots) {
		if raw, sha := s.LookupLoadedJarBytes(siteID, trimmed); len(raw) > 0 {
			return raw, sha, nil
		}
	}
	if _, err := s.RequireJavaSite(ctx, siteID); err != nil {
		return nil, "", err
	}
	call, err := s.h.NewRemotePluginClient(ctx, siteID, s.h.FileTimeout())
	if err != nil {
		return nil, "", err
	}
	defer call.Cancel()
	return s.FetchOrLookupLoadedJarForCompile(call.Ctx, call.Site, call.Keys, call.Sess, trimmed, allowedRoots)
}
