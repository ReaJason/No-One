package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
)

func validateSiteProxyConfig(siteID, proxyURL, proxySiteID string) error {
	trimmedURL := strings.TrimSpace(proxyURL)
	trimmedSiteID := strings.TrimSpace(proxySiteID)
	if trimmedURL != "" && trimmedSiteID != "" {
		return ErrProxyConflict
	}
	if trimmedSiteID != "" && trimmedSiteID == strings.TrimSpace(siteID) {
		return fmt.Errorf("%w: site %s cannot proxy through itself", ErrProxyConflict, strings.TrimSpace(siteID))
	}
	return nil
}

func (s *Store) CreateSite(ctx context.Context, site Site) error {
	if err := validateSiteProxyConfig(site.ID, site.ProxyURL, site.ProxySiteID); err != nil {
		return err
	}
	if site.TrafficProfile != nil {
		if err := site.TrafficProfile.Validate(); err != nil {
			return err
		}
	}
	groupID := strings.TrimSpace(site.GroupID)
	if groupID == "" {
		groupID = DefaultGroupID
	}
	profileJSON := ""
	if site.TrafficProfile != nil {
		if raw, marshalErr := json.Marshal(site.TrafficProfile); marshalErr == nil {
			profileJSON = string(raw)
		}
	}
	if site.TrafficProfileID == "" {
		site.TrafficProfileID = "nnep-http-raw-v1"
	}
	lifecycleStatus := strings.TrimSpace(site.LifecycleStatus)
	if lifecycleStatus == "" {
		if site.ArchivedAt != nil {
			lifecycleStatus = "archived"
		} else {
			lifecycleStatus = "active"
		}
	}
	if err := ValidateSiteLifecycleStatus(lifecycleStatus); err != nil {
		return err
	}
	siteBaseIDHex := strings.ToLower(strings.TrimSpace(site.SiteBaseIDHex))
	preferredStreamMode := strings.TrimSpace(site.PreferredStreamMode)
	if err := ValidatePreferredStreamMode(preferredStreamMode); err != nil {
		return err
	}
	capsJSON := "{}"
	if site.Capabilities != nil {
		if raw, marshalErr := json.Marshal(site.Capabilities); marshalErr == nil {
			capsJSON = string(raw)
		}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sites (id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify, ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names, custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound, last_connected_at, last_error, created_at, archived_at, traffic_profile_id, traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash, site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode, env_tags_json, status, proxy_site_id, relay_pipeline_id, relay_vars_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		site.ID, groupID, site.Name, site.Runtime, site.Endpoint, site.ProxyURL, boolToInt(site.ProxyHasAuth), boolToInt(site.TLSVerify), site.CACertPEM, site.TLSFingerprint, site.TLSJA3,
		encodeStringSliceJSON(site.CustomHeaderNames), encodeStringSliceJSON(site.CustomQueryParamNames),
		encodeStringMapJSON(site.CustomHeaders), encodeStringMapJSON(site.CustomQueryParams), strings.ToLower(strings.TrimSpace(site.PSKHex)),
		site.CredentialRef, boolToInt(site.CredentialBound), site.LastConnectedAt, site.LastError, site.CreatedAt, site.ArchivedAt, site.TrafficProfileID, profileJSON, site.TrafficProfileHash, site.PendingTrafficHash, site.DeployedTrafficHash,
		siteBaseIDHex, site.MountType, capsJSON, preferredStreamMode, encodeStringSliceJSON(site.EnvTags), lifecycleStatus, nullableForeignID(site.ProxySiteID), nullableForeignID(site.RelayPipelineID), encodeStringMapJSON(site.RelayVars),
	)
	return err
}

// UpdateSiteConfig atomically updates only configuration columns without overwriting
// concurrent runtime status updates (last_connected_at, last_error, archived_at).
func (s *Store) UpdateSiteConfig(ctx context.Context, site Site) error {
	if err := validateSiteProxyConfig(site.ID, site.ProxyURL, site.ProxySiteID); err != nil {
		return err
	}
	if site.TrafficProfile != nil {
		if err := site.TrafficProfile.Validate(); err != nil {
			return err
		}
	}
	groupID := strings.TrimSpace(site.GroupID)
	if groupID == "" {
		groupID = DefaultGroupID
	}
	if site.TrafficProfileID == "" {
		site.TrafficProfileID = "nnep-http-raw-v1"
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET group_id = ?, name = ?, runtime = ?, endpoint = ?, proxy_url = ?, proxy_has_auth = ?, proxy_site_id = ?, tls_verify = ?, ca_cert_pem = ?, tls_fingerprint = ?, tls_ja3 = ?, custom_header_names = ?, custom_query_param_names = ?, custom_headers_json = ?, custom_query_params_json = ?, credential_bound = ?, traffic_profile_id = ?, traffic_profile_json = ?, traffic_profile_hash = ?, pending_hash = ?, deployed_traffic_hash = ?, relay_pipeline_id = ?, relay_vars_json = ?
		 WHERE id = ?`,
		groupID, site.Name, site.Runtime, site.Endpoint, site.ProxyURL, boolToInt(site.ProxyHasAuth), nullableForeignID(site.ProxySiteID),
		boolToInt(site.TLSVerify), site.CACertPEM, site.TLSFingerprint, site.TLSJA3, encodeStringSliceJSON(site.CustomHeaderNames), encodeStringSliceJSON(site.CustomQueryParamNames), encodeStringMapJSON(site.CustomHeaders), encodeStringMapJSON(site.CustomQueryParams), boolToInt(site.CredentialBound), site.TrafficProfileID, trafficProfileJSON(site.TrafficProfile), site.TrafficProfileHash, site.PendingTrafficHash, site.DeployedTrafficHash, nullableForeignID(site.RelayPipelineID), encodeStringMapJSON(site.RelayVars), site.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSiteFromImport(ctx context.Context, site Site, clearArchived bool) error {
	if err := validateSiteProxyConfig(site.ID, site.ProxyURL, site.ProxySiteID); err != nil {
		return err
	}
	if site.TrafficProfile != nil {
		if err := site.TrafficProfile.Validate(); err != nil {
			return err
		}
	}
	groupID := strings.TrimSpace(site.GroupID)
	if groupID == "" {
		groupID = DefaultGroupID
	}
	if site.TrafficProfileID == "" {
		site.TrafficProfileID = "nnep-http-raw-v1"
	}
	preferredStreamMode := strings.TrimSpace(site.PreferredStreamMode)
	if err := ValidatePreferredStreamMode(preferredStreamMode); err != nil {
		return err
	}
	siteBaseIDHex := strings.ToLower(strings.TrimSpace(site.SiteBaseIDHex))
	query := `UPDATE sites SET group_id = ?, name = ?, runtime = ?, endpoint = ?, proxy_url = ?, proxy_has_auth = ?, proxy_site_id = ?, tls_verify = ?, ca_cert_pem = ?, tls_fingerprint = ?, tls_ja3 = ?, custom_header_names = ?, custom_query_param_names = ?, custom_headers_json = ?, custom_query_params_json = ?, psk_hex = ?, credential_bound = 1, traffic_profile_id = ?, traffic_profile_json = ?, traffic_profile_hash = ?, pending_hash = '', deployed_traffic_hash = ?, site_base_id_hex = ?, preferred_stream_mode = ?, env_tags_json = ?, relay_pipeline_id = ?, relay_vars_json = ?`
	if clearArchived {
		query += `, archived_at = NULL, status = 'active'`
	}
	query += ` WHERE id = ?`
	res, err := s.db.ExecContext(ctx,
		query,
		groupID, site.Name, site.Runtime, site.Endpoint, site.ProxyURL, boolToInt(site.ProxyHasAuth), nullableForeignID(site.ProxySiteID),
		boolToInt(site.TLSVerify), site.CACertPEM, site.TLSFingerprint, site.TLSJA3,
		encodeStringSliceJSON(site.CustomHeaderNames), encodeStringSliceJSON(site.CustomQueryParamNames),
		encodeStringMapJSON(site.CustomHeaders), encodeStringMapJSON(site.CustomQueryParams),
		strings.ToLower(strings.TrimSpace(site.PSKHex)),
		site.TrafficProfileID, trafficProfileJSON(site.TrafficProfile), site.TrafficProfileHash, site.DeployedTrafficHash,
		siteBaseIDHex, preferredStreamMode, encodeStringSliceJSON(site.EnvTags), nullableForeignID(site.RelayPipelineID), encodeStringMapJSON(site.RelayVars), site.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSitePSKHex(ctx context.Context, siteID, pskHex string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET psk_hex = ? WHERE id = ?`,
		strings.ToLower(strings.TrimSpace(pskHex)), siteID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSiteCredentialBound atomically updates only the credential_bound flag.
func (s *Store) SetSiteCredentialBound(ctx context.Context, siteID string, bound bool) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET credential_bound = ? WHERE id = ?`,
		boolToInt(bound), siteID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSiteRuntime(ctx context.Context, siteID, siteRuntime string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET runtime = ? WHERE id = ?`, siteRuntime, siteID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSiteArchivedAt atomically updates only the archived_at column.
func (s *Store) SetSiteArchivedAt(ctx context.Context, siteID string, archivedAt *string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET archived_at = ? WHERE id = ?`,
		archivedAt, siteID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSite(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	refSites, err := querySiteRefsTx(ctx, tx, id)
	if err != nil {
		return err
	}
	refProxies, err := queryProxyRefsTx(ctx, tx, id)
	if err != nil {
		return err
	}

	if len(refSites) > 0 || len(refProxies) > 0 {
		return &SiteInUseAsProxyError{
			SiteID:             id,
			ReferencingSites:   refSites,
			ReferencingProxies: refProxies,
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// RecordSiteConnectionResult atomically updates only connection status fields without
// overwriting concurrent archive/endpoint/credential edits.
func (s *Store) RecordSiteConnectionResult(ctx context.Context, siteID, expectedEndpoint string, connectedAt *string, lastErr string) error {
	if connectedAt != nil {
		_, err := s.db.ExecContext(ctx,
			`UPDATE sites SET last_connected_at = ?, last_error = ''
			 WHERE id = ? AND endpoint = ? AND archived_at IS NULL`,
			*connectedAt, siteID, expectedEndpoint,
		)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE sites SET last_error = ?
		 WHERE id = ? AND endpoint = ? AND archived_at IS NULL`,
		lastErr, siteID, expectedEndpoint,
	)
	return err
}

func extractSnapshotSummaryFromBody(bodyJSON string) (*SiteHostOS, *SiteRuntimeInfo, error) {
	if strings.TrimSpace(bodyJSON) == "" {
		return nil, nil, nil
	}
	var payload struct {
		Host struct {
			OSFamily      string `json:"os_family"`
			OSName        string `json:"os_name"`
			OSVersion     string `json:"os_version"`
			KernelVersion string `json:"kernel_version"`
			Arch          string `json:"arch"`
		} `json:"host"`
		Container *struct {
			IsContainer bool   `json:"is_container"`
			Runtime     string `json:"runtime"`
			K8sDetected bool   `json:"k8s_detected"`
		} `json:"container"`
		Runtime struct {
			LanguageVersion string `json:"language_version"`
			Container       string `json:"container"`
			SAPIOrHost      string `json:"sapi_or_host"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal([]byte(bodyJSON), &payload); err != nil {
		return nil, nil, fmt.Errorf("decode snapshot summary: %w", err)
	}

	var hostOS *SiteHostOS
	osInfo := SiteHostOS{
		OSFamily:      strings.TrimSpace(payload.Host.OSFamily),
		OSName:        strings.TrimSpace(payload.Host.OSName),
		OSVersion:     strings.TrimSpace(payload.Host.OSVersion),
		KernelVersion: strings.TrimSpace(payload.Host.KernelVersion),
		Arch:          strings.TrimSpace(payload.Host.Arch),
	}
	if payload.Container != nil && (payload.Container.IsContainer || payload.Container.K8sDetected) {
		osInfo.IsContainer = true
		osInfo.K8sDetected = payload.Container.K8sDetected
		cRuntime := strings.TrimSpace(payload.Container.Runtime)
		if cRuntime != "" && !strings.EqualFold(cRuntime, "none") && !strings.EqualFold(cRuntime, "unknown") {
			osInfo.ContainerRuntime = cRuntime
		}
	}
	if (osInfo.OSFamily != "" && !strings.EqualFold(osInfo.OSFamily, "unknown")) ||
		osInfo.OSName != "" ||
		osInfo.OSVersion != "" ||
		osInfo.KernelVersion != "" ||
		osInfo.IsContainer {
		hostOS = &osInfo
	}

	var runtimeInfo *SiteRuntimeInfo
	rt := SiteRuntimeInfo{
		Version:    strings.TrimSpace(payload.Runtime.LanguageVersion),
		Container:  strings.TrimSpace(payload.Runtime.Container),
		SAPIOrHost: strings.TrimSpace(payload.Runtime.SAPIOrHost),
	}
	if rt.Version != "" || rt.Container != "" || rt.SAPIOrHost != "" {
		runtimeInfo = &rt
	}

	return hostOS, runtimeInfo, nil
}

func (s *Store) GetSiteSnapshotStat(ctx context.Context, siteID string) (SiteSnapshotStat, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT snapshot_count, latest_received_at,
		        has_host_os, os_family, os_name, os_version, kernel_version, arch,
		        is_container, container_runtime, k8s_detected,
		        has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		 FROM site_snapshot_summaries
		 WHERE site_id = ?`, siteID,
	)
	stat, err := scanSiteSnapshotSummaryStat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteSnapshotStat{}, nil
	}
	if err != nil {
		return SiteSnapshotStat{}, err
	}
	return stat, nil
}

func (s *Store) GetAllSiteSnapshotStats(ctx context.Context, filter ...SiteListFilter) (map[string]SiteSnapshotStat, error) {
	f := resolveSiteListFilter(filter)
	var (
		q    string
		args []any
	)
	if f.GroupID == "" && f.IncludeArchived {
		q = `SELECT site_id, snapshot_count, latest_received_at,
		            has_host_os, os_family, os_name, os_version, kernel_version, arch,
		            is_container, container_runtime, k8s_detected,
		            has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		     FROM site_snapshot_summaries`
	} else {
		where, wArgs := buildSiteWhereClause("s", f)
		q = `SELECT ss.site_id, ss.snapshot_count, ss.latest_received_at,
		            ss.has_host_os, ss.os_family, ss.os_name, ss.os_version, ss.kernel_version, ss.arch,
		            ss.is_container, ss.container_runtime, ss.k8s_detected,
		            ss.has_runtime_info, ss.runtime_version, ss.runtime_container, ss.runtime_sapi_or_host
		     FROM sites s
		     JOIN site_snapshot_summaries ss ON ss.site_id = s.id` + where
		args = wArgs
	}
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]SiteSnapshotStat)
	for rows.Next() {
		siteID, stat, err := scanSiteSnapshotSummaryWithSiteID(rows)
		if err != nil {
			return nil, err
		}
		out[siteID] = stat
	}
	return out, rows.Err()
}

func (s *Store) GetAllSiteLatestRuns(ctx context.Context, filter ...SiteListFilter) (map[string]CollectionRun, error) {
	f := resolveSiteListFilter(filter)
	where, args := buildSiteWhereClause("s", f)
	q := `SELECT r.id, r.site_id, r.client_id, r.idempotency_key, r.params_hash,
	             r.status, r.started_at, r.finished_at, r.error_code, r.error_detail
	      FROM sites s
	      JOIN collection_runs r
	        ON r.id = (
	          SELECT cr.id
	          FROM collection_runs cr
	          WHERE cr.site_id = s.id
	          ORDER BY cr.started_at DESC, cr.id DESC
	          LIMIT 1
	        )` + where
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]CollectionRun)
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[r.SiteID] = *r
	}
	return out, rows.Err()
}

const siteSelectColumns = `s.id, s.group_id, s.name, s.runtime, s.endpoint, s.proxy_url, s.proxy_has_auth, s.proxy_site_id, s.tls_verify, s.ca_cert_pem, s.tls_fingerprint, s.tls_ja3, s.custom_header_names, s.custom_query_param_names, s.custom_headers_json, s.custom_query_params_json, s.psk_hex, s.credential_ref, s.credential_bound, s.last_connected_at, s.last_error, s.created_at, s.archived_at, s.traffic_profile_id, s.traffic_profile_json, s.traffic_profile_hash, s.pending_hash, s.deployed_traffic_hash, s.site_base_id_hex, s.mount_type, s.capabilities_json, s.preferred_stream_mode, s.env_tags_json, s.status, s.relay_pipeline_id, s.relay_vars_json, rp.id, rp.name, rp.description, rp.version, rp.is_builtin, rp.spec_hash, rp.spec_json, rp.created_at, rp.updated_at`

func (s *Store) GetSite(ctx context.Context, id string) (*Site, error) {
	row := s.reader().QueryRowContext(ctx,
		`SELECT `+siteSelectColumns+`
		 FROM sites s
		 LEFT JOIN relay_pipelines rp ON rp.id = s.relay_pipeline_id
		 WHERE s.id = ?`, id)
	return scanSite(row)
}

func (s *Store) ListSites(ctx context.Context, includeArchived bool) ([]Site, error) {
	return s.ListSitesFiltered(ctx, SiteListFilter{IncludeArchived: includeArchived})
}

func (s *Store) ListSitesFiltered(ctx context.Context, filter SiteListFilter) ([]Site, error) {
	f := resolveSiteListFilter([]SiteListFilter{filter})
	where, args := buildSiteWhereClause("s", f)
	q := `SELECT ` + siteSelectColumns + ` FROM sites s LEFT JOIN relay_pipelines rp ON rp.id = s.relay_pipeline_id` + where + ` ORDER BY s.created_at ASC, s.id ASC`
	rows, err := s.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		st, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

func scanSite(sc rowScanner) (*Site, error) {
	var st Site
	var proxyAuth, tlsV, credB int
	var customHeaderNamesJSON, customQueryParamNamesJSON string
	var customHeadersMapJSON, customQueryParamsMapJSON string
	var trafficProfileJSONRaw string
	var capabilitiesJSONRaw, envTagsJSONRaw string
	var proxySiteID, lastConn, archived sql.NullString
	var relayPipelineID sql.NullString
	var relayVarsJSON string
	var rpID, rpName, rpDesc, rpSpecHash, rpSpecJSON, rpCreatedAt, rpUpdatedAt sql.NullString
	var rpVersion, rpIsBuiltin sql.NullInt64
	err := sc.Scan(
		&st.ID, &st.GroupID, &st.Name, &st.Runtime, &st.Endpoint, &st.ProxyURL, &proxyAuth, &proxySiteID, &tlsV, &st.CACertPEM, &st.TLSFingerprint, &st.TLSJA3,
		&customHeaderNamesJSON, &customQueryParamNamesJSON, &customHeadersMapJSON, &customQueryParamsMapJSON, &st.PSKHex, &st.CredentialRef, &credB, &lastConn, &st.LastError, &st.CreatedAt, &archived, &st.TrafficProfileID, &trafficProfileJSONRaw, &st.TrafficProfileHash, &st.PendingTrafficHash, &st.DeployedTrafficHash,
		&st.SiteBaseIDHex, &st.MountType, &capabilitiesJSONRaw, &st.PreferredStreamMode, &envTagsJSONRaw, &st.LifecycleStatus,
		&relayPipelineID, &relayVarsJSON,
		&rpID, &rpName, &rpDesc, &rpVersion, &rpIsBuiltin, &rpSpecHash, &rpSpecJSON, &rpCreatedAt, &rpUpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(st.GroupID) == "" {
		st.GroupID = DefaultGroupID
	}
	if proxySiteID.Valid {
		st.ProxySiteID = strings.TrimSpace(proxySiteID.String)
	}
	if relayPipelineID.Valid {
		st.RelayPipelineID = strings.TrimSpace(relayPipelineID.String)
	}
	st.RelayVars = decodeStringMapJSON(relayVarsJSON)
	if rpID.Valid && strings.TrimSpace(rpID.String) != "" {
		hydrated := decodeRelayPipelineRow(
			rpID.String,
			rpName.String,
			rpDesc.String,
			int(rpVersion.Int64),
			int(rpIsBuiltin.Int64),
			rpSpecHash.String,
			rpSpecJSON.String,
			rpCreatedAt.String,
			rpUpdatedAt.String,
			0,
		)
		st.RelayPipeline = &hydrated
	}
	st.CustomHeaderNames = decodeStringSliceJSON(customHeaderNamesJSON)
	st.CustomQueryParamNames = decodeStringSliceJSON(customQueryParamNamesJSON)
	st.CustomHeaders = decodeStringMapJSON(customHeadersMapJSON)
	st.CustomQueryParams = decodeStringMapJSON(customQueryParamsMapJSON)
	st.EnvTags = decodeStringSliceJSON(envTagsJSONRaw)
	st.ProxyHasAuth = proxyAuth != 0
	st.TLSVerify = tlsV != 0
	st.CredentialBound = credB != 0
	if strings.TrimSpace(trafficProfileJSONRaw) != "" {
		var profile traffic.TrafficProfile
		if json.Unmarshal([]byte(trafficProfileJSONRaw), &profile) == nil {
			st.TrafficProfile = &profile
		}
	}
	if trimmed := strings.TrimSpace(capabilitiesJSONRaw); trimmed != "" && trimmed != "{}" {
		var caps handshake.EndpointCapabilities
		if json.Unmarshal([]byte(trimmed), &caps) == nil && caps.Status != "" {
			st.Capabilities = &caps
		}
	}
	if lastConn.Valid {
		v := lastConn.String
		st.LastConnectedAt = &v
	}
	if archived.Valid {
		v := archived.String
		st.ArchivedAt = &v
	}
	return &st, nil
}

func querySiteRefsTx(ctx context.Context, tx *sql.Tx, siteID string) ([]SiteRef, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name FROM sites WHERE proxy_site_id = ? ORDER BY created_at ASC, id ASC`, siteID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []SiteRef{}
	for rows.Next() {
		var ref SiteRef
		if err := rows.Scan(&ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func queryProxyRefsTx(ctx context.Context, tx *sql.Tx, siteID string) ([]ProxyRef, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name FROM tunnel_proxies WHERE outlet_site_id = ? ORDER BY created_at ASC, id ASC`, siteID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []ProxyRef{}
	for rows.Next() {
		var ref ProxyRef
		if err := rows.Scan(&ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}
