package app

import (
	"context"
	"strings"
	"time"

	appdotnet "noone/internal/app/dotnet"
	"noone/internal/app/hostdeps"
	appjava "noone/internal/app/java"
	apptransfers "noone/internal/app/transfers"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
	"noone/internal/javaexec"
	"noone/internal/privilege"
	"noone/internal/store"
)

// serviceHostAdapter adapts *Service to the narrow hostdeps interfaces used by
// domain subpackages under internal/app/.
type serviceHostAdapter struct {
	svc *Service
}

func (a *serviceHostAdapter) Store() *store.Store          { return a.svc.store }
func (a *serviceHostAdapter) Sessions() *session.Manager   { return a.svc.sessions }
func (a *serviceHostAdapter) DownloadsDir() string         { return a.svc.downloadsDir }
func (a *serviceHostAdapter) PingTimeout() time.Duration   { return a.svc.pingTimeout }
func (a *serviceHostAdapter) FileTimeout() time.Duration   { return a.svc.fileTimeout }
func (a *serviceHostAdapter) ErrorCodeOf(err error) string { return errorCodeOf(err) }
func (a *serviceHostAdapter) ErrorResultDetails(err error) map[string]any {
	return errorResultDetails(err)
}

func (a *serviceHostAdapter) BuildActivityAuthScope(ctx context.Context, actor hostdeps.Actor, siteID, requiredScope string, effectiveRoots []string) *store.ActivityAuthScope {
	return a.svc.buildActivityAuthScope(ctx, actor, siteID, requiredScope, effectiveRoots)
}

func (a *serviceHostAdapter) LogActivity(ctx context.Context, actor hostdeps.Actor, action, siteID, targetPath, decision, resultCode string) {
	a.svc.logActivity(ctx, actor, action, siteID, targetPath, decision, resultCode)
}

func (a *serviceHostAdapter) LogActivityWithDetails(ctx context.Context, actor hostdeps.Actor, action, siteID, targetPath, decision, resultCode string, details *store.ActivityDetails) {
	a.svc.logActivityWithDetails(ctx, actor, action, siteID, targetPath, decision, resultCode, details)
}

func (a *serviceHostAdapter) EffectiveSitePluginPermission(ctx context.Context, siteID string) (scopes, roots []string, expiresAt *string, expired bool) {
	return a.svc.EffectiveSitePluginPermission(ctx, siteID)
}

func (a *serviceHostAdapter) ResolveActiveSiteAndKeys(ctx context.Context, siteID string) (*hostdeps.ResolvedSiteContext, error) {
	return a.svc.resolveActiveSiteAndKeys(ctx, siteID)
}

func (a *serviceHostAdapter) AcquireSiteSession(resolved *hostdeps.ResolvedSiteContext, timeout time.Duration) (session.EndpointSession, error) {
	return a.svc.acquireSiteSession(resolved, timeout)
}

func (a *serviceHostAdapter) NewRemotePluginClient(ctx context.Context, siteID string, timeout time.Duration) (*hostdeps.RemotePluginCall, error) {
	call, err := a.svc.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		return nil, err
	}
	return &hostdeps.RemotePluginCall{
		Ctx:    call.ctx,
		Site:   call.site,
		Keys:   call.keys,
		Sess:   call.sess,
		Cancel: call.cancel,
	}, nil
}

func (a *serviceHostAdapter) ResolveBuiltinPluginArtifact(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, pluginID string) ([]byte, string, string, string, error) {
	return a.svc.resolveBuiltinPluginArtifact(ctx, site, keys, pc, pluginID)
}

func (a *serviceHostAdapter) SiteConnectionPreferences(ctx context.Context, siteID string) store.SiteConnectionPreferences {
	return a.svc.siteConnectionPreferences(ctx, siteID)
}

func (a *serviceHostAdapter) UploadPayloadSplitBytes(ctx context.Context, siteID string) int {
	return a.svc.uploadPayloadSplitBytes(ctx, siteID)
}

func (a *serviceHostAdapter) HasUploadURLPool(ctx context.Context, siteID string) bool {
	return len(a.svc.siteConnectionPreferences(ctx, siteID).UploadURLs) > 0
}

func (a *serviceHostAdapter) ActiveTransportForSite(siteID string) string {
	return a.svc.ActiveTransportForSite(siteID)
}

func (a *serviceHostAdapter) NewFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error) {
	return a.svc.newFSClient(ctx, siteID)
}

func (a *serviceHostAdapter) FilePathExistsWithRoots(ctx context.Context, siteID, remotePath string, allowedRoots []string) (bool, error) {
	return a.svc.FilePathExistsWithRoots(ctx, siteID, remotePath, allowedRoots)
}

func (a *serviceHostAdapter) PersistFileTransferSnapshot(task apptransfers.FileTransferTask) {
	a.svc.persistFileTransferSnapshot(task)
}

func (a *serviceHostAdapter) DecisionForFileErr(err error) string {
	return decisionForFileErr(err)
}

func (a *serviceHostAdapter) RecordFSDirCache(siteID string, resp *fsmanager.ListResponse) {
	a.svc.recordFSDirCache(siteID, resp)
}

func (a *serviceHostAdapter) RecordFSFileCache(siteID string, req fsmanager.ReadRequest, resp *fsmanager.ReadResponse) {
	a.svc.recordFSFileCache(siteID, req, resp)
}

func (a *serviceHostAdapter) RecordFSFileWriteCache(siteID string, req fsmanager.WriteRequest, resp *fsmanager.WriteResponse) {
	a.svc.recordFSFileWriteCache(siteID, req, resp)
}

func (a *serviceHostAdapter) ArchivePlanWarnings(paths []string, output string) ([]string, error) {
	return archivePlanWarnings(paths, output)
}

func (a *serviceHostAdapter) BuiltinPluginExecDefaultTimeoutMS(pluginID string) uint32 {
	return builtinPluginExecDefaultTimeoutMS(pluginID)
}

func (a *serviceHostAdapter) ValidateTransferCarrierForSite(site *store.Site, direction string, chunkSize int) error {
	return apptransfers.ValidateTransferCarrierForSite(site, apptransfers.TransferDirection(direction), chunkSize)
}

func (a *serviceHostAdapter) Privileges() *privilege.Manager {
	return a.svc.privileges
}

func (a *serviceHostAdapter) ReportProgress(ctx context.Context, progress, total float64, message string) {
	ReportProgress(ctx, progress, total, message)
}

func (a *serviceHostAdapter) SHA256Prefix(data []byte, n int) string {
	return sha256Prefix(data, n)
}

func (a *serviceHostAdapter) SummarizeText(s string, maxLen int) string {
	return summarizeText(s, maxLen)
}

func (a *serviceHostAdapter) InspectDotNetBundleList(ctx context.Context, actor hostdeps.Actor, siteID string) (*appdotnet.DotNetExecEnvelope, error) {
	return a.svc.InspectDotNetBundle(ctx, actor, siteID, DotNetBundleInspectInput{Action: "list_bundles"})
}

func (a *serviceHostAdapter) InspectDotNetInteropStatus(ctx context.Context, actor hostdeps.Actor, siteID string) (*appdotnet.DotNetExecEnvelope, error) {
	return a.svc.InspectDotNetInterop(ctx, actor, siteID, DotNetInteropInspectInput{Action: "status"})
}

func (a *serviceHostAdapter) ResolveCodeExecLayerOverride(layerID string) ([]byte, bool, error) {
	if resolveCodeExecLayerOverride == nil {
		return nil, false, nil
	}
	raw, err := resolveCodeExecLayerOverride(layerID)
	return raw, true, err
}

func (a *serviceHostAdapter) ResolveJavaInspectorLayerPayload(site *store.Site, keys envelope.DerivedKeys, layerID string) ([]byte, string, error) {
	return a.svc.resolveJavaInspectorLayerPayload(site, keys, layerID)
}

func (a *serviceHostAdapter) GetCachedJavaPayload(siteID, endpoint, keyHash, layerID, variantID string) ([]byte, bool) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	if cur := a.svc.pluginClients[siteID]; cur != nil && cur.keyHash == keyHash && cur.ep == endpoint {
		if entry, ok := cur.javaPayloads[layerID]; ok && entry.variantID == variantID && len(entry.payload) > 0 {
			return entry.payload, true
		}
	}
	return nil, false
}

func (a *serviceHostAdapter) SetCachedJavaPayload(site *store.Site, keyHash, layerID, variantID string, payload []byte) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.ensurePluginClientLocked(site, keyHash)
	cur.javaPayloads[layerID] = cachedPluginPayload{variantID: variantID, payload: payload}
}

func (a *serviceHostAdapter) ensurePluginClientLocked(site *store.Site, keyHash string) *cachedPluginClient {
	cur := a.svc.pluginClients[site.ID]
	if cur == nil || cur.keyHash != keyHash || cur.ep != site.Endpoint {
		cur = &cachedPluginClient{
			keyHash:           keyHash,
			ep:                site.Endpoint,
			javaPayloads:      make(map[string]cachedPluginPayload),
			stagedHostLayers:  make(map[string]string),
			loadedJarBytes:    make(map[string][]byte),
			loadedJarSHA:      make(map[string]string),
			loadedJarDiskPath: make(map[string]string),
			loadedJarMeta:     make(map[string]*loadedJarMeta),
		}
		a.svc.pluginClients[site.ID] = cur
	}
	if cur.javaPayloads == nil {
		cur.javaPayloads = make(map[string]cachedPluginPayload)
	}
	if cur.stagedHostLayers == nil {
		cur.stagedHostLayers = make(map[string]string)
	}
	if cur.loadedJarBytes == nil {
		cur.loadedJarBytes = make(map[string][]byte)
	}
	if cur.loadedJarSHA == nil {
		cur.loadedJarSHA = make(map[string]string)
	}
	if cur.loadedJarDiskPath == nil {
		cur.loadedJarDiskPath = make(map[string]string)
	}
	if cur.loadedJarMeta == nil {
		cur.loadedJarMeta = make(map[string]*loadedJarMeta)
	}
	return cur
}

func (a *serviceHostAdapter) EnsureSitePluginCache(site *store.Site, keyHash string) {
	a.svc.mu.Lock()
	_ = a.ensurePluginClientLocked(site, keyHash)
	a.svc.mu.Unlock()
}

func (a *serviceHostAdapter) UpdateCodeExecHostID(site *store.Site, keyHash, hostID string) bool {
	if hostID == "" {
		return false
	}
	a.svc.mu.Lock()
	cur := a.ensurePluginClientLocked(site, keyHash)
	changed := cur.codeExecHostID != "" && cur.codeExecHostID != hostID
	if changed {
		clear(cur.stagedHostLayers)
		clear(cur.loadedJarBytes)
		clear(cur.loadedJarSHA)
		clear(cur.loadedJarDiskPath)
		clear(cur.loadedJarMeta)
	}
	cur.codeExecHostID = hostID
	a.svc.mu.Unlock()
	if changed && a.svc.javaExec != nil {
		a.svc.javaExec.ClearPendingJarUploads(site.ID)
	}
	return changed
}

func (a *serviceHostAdapter) IsHostLayerStaged(siteID, endpoint, keyHash, layerID, layerSHA string) bool {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	return cur != nil && cur.keyHash == keyHash && cur.ep == endpoint && cur.stagedHostLayers[layerID] == layerSHA
}

func (a *serviceHostAdapter) IsHostLayerStagedAny(siteID, endpoint, keyHash, layerID string) bool {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	return cur != nil && cur.keyHash == keyHash && cur.ep == endpoint && cur.stagedHostLayers[layerID] != ""
}

func (a *serviceHostAdapter) RecordHostLayerStaged(site *store.Site, keyHash, layerID, layerSHA string) {
	a.svc.mu.Lock()
	cur := a.ensurePluginClientLocked(site, keyHash)
	cur.stagedHostLayers[layerID] = layerSHA
	a.svc.mu.Unlock()
}

func (a *serviceHostAdapter) IsHostResident(siteID, endpoint, keyHash string) bool {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	return cur != nil && cur.keyHash == keyHash && cur.ep == endpoint && cur.codeExecHostID != ""
}

func (a *serviceHostAdapter) RememberSiteProbedJakarta(siteID string, isJakarta bool) {
	if siteID == "" {
		return
	}
	v := isJakarta
	a.svc.mu.Lock()
	if cur := a.svc.pluginClients[siteID]; cur != nil {
		cur.probedJakarta = &v
	}
	a.svc.mu.Unlock()
}

func (a *serviceHostAdapter) CachedSiteProbedJakarta(siteID string) *bool {
	if siteID == "" {
		return nil
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	if cur := a.svc.pluginClients[siteID]; cur != nil && cur.probedJakarta != nil {
		v := *cur.probedJakarta
		return &v
	}
	return nil
}

func (a *serviceHostAdapter) LookupLoadedJarBytes(siteID, jarID string) ([]byte, string) {
	if siteID == "" || jarID == "" {
		return nil, ""
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	if cur == nil {
		return nil, ""
	}
	raw := cur.loadedJarBytes[jarID]
	if len(raw) == 0 {
		return nil, cur.loadedJarSHA[jarID]
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	return cp, cur.loadedJarSHA[jarID]
}

func (a *serviceHostAdapter) LookupLoadedJarSHA(siteID, jarID string) string {
	if siteID == "" || jarID == "" {
		return ""
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	if cur == nil {
		return ""
	}
	return cur.loadedJarSHA[jarID]
}

func (a *serviceHostAdapter) LookupCachedJarForDB(siteID, jarID string) (diskPath string, rawBytes []byte, sha string, found bool) {
	if siteID == "" || jarID == "" {
		return "", nil, "", false
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	if cur == nil {
		return "", nil, "", false
	}
	dp := cur.loadedJarDiskPath[jarID]
	sh := strings.ToLower(strings.TrimSpace(cur.loadedJarSHA[jarID]))
	if dp != "" && dp != memoryJarSentinelPath {
		return dp, nil, sh, true
	}
	if b := cur.loadedJarBytes[jarID]; len(b) > 0 {
		copied := append([]byte(nil), b...)
		if sh == "" {
			sh = javaexec.SHA256Hex(copied)
		}
		return "", copied, sh, true
	}
	return "", nil, sh, false
}

func (a *serviceHostAdapter) SnapshotCachedJarNodes(siteID string) map[string]appjava.CachedJarNode {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	if cur == nil {
		return nil
	}
	out := make(map[string]appjava.CachedJarNode, len(cur.loadedJarMeta)+len(cur.loadedJarDiskPath))
	for jid, dp := range cur.loadedJarDiskPath {
		if strings.TrimSpace(dp) != "" {
			n := out[jid]
			n.DiskPath = strings.TrimSpace(dp)
			out[jid] = n
		}
	}
	for jid, meta := range cur.loadedJarMeta {
		if meta == nil {
			continue
		}
		n := out[jid]
		if dp := strings.TrimSpace(meta.diskPath); dp != "" {
			n.DiskPath = dp
		}
		n.ParentJarIDs = append([]string(nil), meta.parentJarIDs...)
		n.HasMeta = true
		out[jid] = n
	}
	return out
}

func (a *serviceHostAdapter) LookupCachedJarNode(siteID, jarID string) appjava.CachedJarNode {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.svc.pluginClients[siteID]
	if cur == nil {
		return appjava.CachedJarNode{}
	}
	var node appjava.CachedJarNode
	if cur.loadedJarDiskPath != nil {
		node.DiskPath = strings.TrimSpace(cur.loadedJarDiskPath[jarID])
	}
	if meta := cur.loadedJarMeta[jarID]; meta != nil {
		if dp := strings.TrimSpace(meta.diskPath); dp != "" {
			node.DiskPath = dp
		}
		node.ParentJarIDs = append([]string(nil), meta.parentJarIDs...)
		node.HasMeta = true
	}
	return node
}

func (a *serviceHostAdapter) RememberLoadedJarMeta(site *store.Site, keyHash, jarID, sha, diskPath string, parentJarIDs []string) {
	if site == nil || jarID == "" {
		return
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.ensurePluginClientLocked(site, keyHash)
	if sha != "" {
		cur.loadedJarSHA[jarID] = strings.ToLower(strings.TrimSpace(sha))
	}
	cleanDiskPath := strings.TrimSpace(diskPath)
	if cleanDiskPath != "" {
		cur.loadedJarDiskPath[jarID] = cleanDiskPath
	} else {
		delete(cur.loadedJarDiskPath, jarID)
	}
	cur.loadedJarMeta[jarID] = &loadedJarMeta{
		sha256:       strings.ToLower(strings.TrimSpace(sha)),
		diskPath:     cleanDiskPath,
		parentJarIDs: append([]string(nil), parentJarIDs...),
	}
}

func (a *serviceHostAdapter) RememberLoadedJarBytesWithSource(site *store.Site, keyHash, jarID string, raw []byte, sha, sourcePath string, parentJarIDs []string) {
	if site == nil || jarID == "" || len(raw) == 0 {
		return
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur := a.ensurePluginClientLocked(site, keyHash)
	cur.loadedJarBytes[jarID] = cp
	if sha != "" {
		cur.loadedJarSHA[jarID] = strings.ToLower(strings.TrimSpace(sha))
	}
	cleanSource := strings.TrimSpace(sourcePath)
	if cleanSource != "" {
		cur.loadedJarDiskPath[jarID] = cleanSource
	} else {
		delete(cur.loadedJarDiskPath, jarID)
	}
	cur.loadedJarMeta[jarID] = &loadedJarMeta{
		sha256:       strings.ToLower(strings.TrimSpace(sha)),
		diskPath:     cleanSource,
		parentJarIDs: append([]string(nil), parentJarIDs...),
	}
}

func (a *serviceHostAdapter) ForgetLoadedJar(siteID, jarID string) {
	if siteID == "" || jarID == "" {
		return
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	if cur := a.svc.pluginClients[siteID]; cur != nil {
		delete(cur.loadedJarBytes, jarID)
		delete(cur.loadedJarSHA, jarID)
		delete(cur.loadedJarDiskPath, jarID)
		delete(cur.loadedJarMeta, jarID)
	}
}

func (a *serviceHostAdapter) DBManager() *dbmanager.Manager {
	return a.svc.dbMgr
}

func (a *serviceHostAdapter) IsNativeWebSocketSite(endpoint string, caps *handshake.EndpointCapabilities) bool {
	return isNativeWebSocketSite(endpoint, caps)
}
