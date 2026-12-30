package webapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/relay"
	"noone/internal/comm/session"
	"noone/internal/comm/tunnel"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/dotnetcontainer"
	"noone/internal/dotnetexec"
	"noone/internal/dotnetgen"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/linuxaudit"
	"noone/internal/portscan"
	"noone/internal/privilege"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
)

func writeErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	if writeCoreDomainErr(w, err) {
		return
	}
	if writeRuntimeFeatureErr(w, err) {
		return
	}
	if writeContainerAndExecErr(w, err) {
		return
	}
	if writeSessionErr(w, err) {
		return
	}
	writeSentinelErr(w, err)
}

func writeCoreDomainErr(w http.ResponseWriter, err error) bool {
	if inUseErr, ok := errors.AsType[*store.SiteInUseAsProxyError](err); ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error_code":    "site_in_use_as_proxy",
			"error_message": inUseErr.Error(),
			"details": map[string]any{
				"referencing_sites":   inUseErr.ReferencingSites,
				"referencing_proxies": inUseErr.ReferencingProxies,
			},
		})
		return true
	}
	if hopErr, ok := errors.AsType[*app.TunnelHopUpgradeRequiredError](err); ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error_code":                  "tunnel_hop_upgrade_required",
			"error_message":               hopErr.Error(),
			"upgrade_required_site_ids":   hopErr.SiteIDs,
			"upgrade_required_site_names": hopErr.SiteNames,
			"details": map[string]any{
				"upgrade_required_site_ids":   hopErr.SiteIDs,
				"upgrade_required_site_names": hopErr.SiteNames,
			},
		})
		return true
	}
	if te, ok := errors.AsType[*tunnel.Error](err); ok {
		writeTunnelErr(w, te)
		return true
	}
	if pe, ok := errors.AsType[*privilege.Error](err); ok {
		writePrivilegeErr(w, pe)
		return true
	}
	if te, ok := errors.AsType[*carrier.TransportError](err); ok {
		writeCarrierTransportErr(w, te)
		return true
	}
	if re, ok := errors.AsType[*relay.RelayError](err); ok {
		writeRelayErr(w, re)
		return true
	}
	return false
}

func writeRelayErr(w http.ResponseWriter, re *relay.RelayError) {
	status := http.StatusBadGateway
	switch re.Code {
	case relay.ErrCodeInvalidPipeline:
		status = http.StatusBadRequest
	case relay.ErrCodeResponseTooLarge:
		status = http.StatusRequestEntityTooLarge
	}
	code := re.ErrorCode()
	if code == "" {
		code = relay.ErrCodeStepFailed
	}
	writeErrCode(w, status, code, re.Error())
}

func writeTunnelErr(w http.ResponseWriter, te *tunnel.Error) {
	status := http.StatusBadGateway
	switch te.Code {
	case tunnel.CodeProxyConflict,
		tunnel.CodeProxySiteNotFound,
		tunnel.CodeProxySiteUnavailable,
		tunnel.CodeProxySiteUnsupported,
		tunnel.CodeProxyChainCycle,
		tunnel.CodeProxyChainTooDeep,
		tunnel.CodeInvalidArgument:
		status = http.StatusBadRequest
	case tunnel.CodeMCPProxySiteUnauthorized, tunnel.CodeDenied, tunnel.CodeRouteBlocked:
		status = http.StatusForbidden
	case tunnel.CodeProxyHopNotStaged, tunnel.CodeSiteInUseAsProxy:
		status = http.StatusConflict
	case tunnel.CodeConnectTimeout, tunnel.CodeDeadlineExceeded, tunnel.CodeIdleTimeout:
		status = http.StatusGatewayTimeout
	case tunnel.CodeStreamLimit, tunnel.CodeBusy, tunnel.CodeResourceExhausted, tunnel.CodeQueueTimeout:
		status = http.StatusServiceUnavailable
	}
	writeErrCode(w, status, te.Code, te.Error())
}

func writePrivilegeErr(w http.ResponseWriter, pe *privilege.Error) {
	status := http.StatusUnprocessableEntity
	switch pe.Code {
	case "invalid_input":
		status = http.StatusBadRequest
	case privilege.CodeElevationUnsupported, privilege.CodeInternalPlugin:
		status = http.StatusForbidden
	case privilege.CodeWorkerBusy, privilege.CodeElevationRequired, privilege.CodeCapabilityExpired,
		privilege.CodeTokenStale, privilege.CodeAlreadyElevated, privilege.CodeCannotUnelevateExistingRoot:
		status = http.StatusConflict
	case privilege.CodeExecutorLost, privilege.CodeAllChainsFailed, "plugin_exec_failed":
		status = http.StatusBadGateway
	case privilege.CodeElevationTimeout, "timeout":
		status = http.StatusGatewayTimeout
	}
	body := map[string]any{
		"error_code":    pe.Code,
		"error_message": pe.Message,
		"retryable":     pe.Retryable,
	}
	if pe.Details != nil {
		body["details"] = pe.Details
	}
	writeJSON(w, status, body)
}

func writeCarrierTransportErr(w http.ResponseWriter, te *carrier.TransportError) {
	normCode, normMsg := carrier.NormalizeErrorCode(te)
	status := http.StatusBadGateway
	switch normCode {
	case carrier.TransportErrTimeout:
		status = http.StatusGatewayTimeout
	case carrier.TransportErrPayloadExceedsCarrierLimit:
		status = http.StatusRequestEntityTooLarge
	case carrier.TransportErrInvalidEndpoint, carrier.TransportErrInvalidCACert, carrier.TransportErrInvalidTLSFingerprint, carrier.TransportErrInvalidProxy, carrier.TransportErrInvalidHeaders:
		status = http.StatusBadRequest
	}
	writeErrCode(w, status, normCode, normMsg)
}

func writeRuntimeFeatureErr(w http.ResponseWriter, err error) bool {
	if fe, ok := errors.AsType[*fsmanager.Error](err); ok {
		writeFSManagerErr(w, fe)
		return true
	}
	if dse, ok := errors.AsType[*desktopscreenshot.Error](err); ok {
		writeDesktopScreenshotErr(w, dse)
		return true
	}
	if ce, ok := errors.AsType[*cmdexec.Error](err); ok {
		writeCmdExecErr(w, ce)
		return true
	}
	if pse, ok := errors.AsType[*portscan.Error](err); ok {
		writePortScanErr(w, pse)
		return true
	}
	if re, ok := errors.AsType[*recon.Error](err); ok {
		writeReconErr(w, re)
		return true
	}
	if pne, ok := errors.AsType[*procnet.Error](err); ok {
		writeProcNetErr(w, pne)
		return true
	}
	if hre, ok := errors.AsType[*httprepeater.Error](err); ok {
		writeHTTPRepeaterErr(w, hre)
		return true
	}
	if hde, ok := errors.AsType[*httpdownload.Error](err); ok {
		writeHTTPDownloadErr(w, hde)
		return true
	}
	return false
}

func writeFSManagerErr(w http.ResponseWriter, fe *fsmanager.Error) {
	status := http.StatusBadRequest
	switch fe.Code {
	case "path_not_found":
		status = http.StatusNotFound
	case "permission_denied", "unsupported_runtime":
		status = http.StatusForbidden
	case "already_exists", "output_exists", "dir_not_empty":
		status = http.StatusConflict
	case "unsafe_archive_entry":
		status = http.StatusUnprocessableEntity
	case "payload_too_large":
		status = http.StatusRequestEntityTooLarge
	case "io_error":
		status = http.StatusInternalServerError
	}
	writeErrCode(w, status, fe.Code, fe.Message)
}

func writeDesktopScreenshotErr(w http.ResponseWriter, dse *desktopscreenshot.Error) {
	status := http.StatusBadRequest
	switch dse.Code {
	case desktopscreenshot.CodeUnsupportedRuntime, desktopscreenshot.CodeUnsupportedPlatform, desktopscreenshot.CodePermissionDenied:
		status = http.StatusForbidden
	}
	body := map[string]any{
		"error_code":    dse.Code,
		"error_message": dse.Message,
	}
	if dse.ReasonCode != "" {
		body["reason_code"] = dse.ReasonCode
	}
	writeJSON(w, status, body)
}

func writeCmdExecErr(w http.ResponseWriter, ce *cmdexec.Error) {
	status := http.StatusBadRequest
	switch ce.Code {
	case "exec_disabled", "unsupported_runtime", cmdexec.CodeOpsecBlocked:
		status = http.StatusForbidden
	case "exec_timeout":
		status = http.StatusGatewayTimeout
	case "exec_failed":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, ce.Code, ce.Message)
}

func writePortScanErr(w http.ResponseWriter, pse *portscan.Error) {
	status := http.StatusBadRequest
	switch pse.Code {
	case "net_disabled", "com_unavailable", "unsupported_runtime":
		status = http.StatusForbidden
	case "scan_timeout":
		status = http.StatusGatewayTimeout
	case "resolve_failed", "scan_failed":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, pse.Code, pse.Message)
}

func writeReconErr(w http.ResponseWriter, re *recon.Error) {
	status := http.StatusBadRequest
	switch re.Code {
	case "net_disabled", "com_unavailable", "unsupported_runtime", "permission_denied":
		status = http.StatusForbidden
	case "timeout", "dns_timeout", "scan_timeout", "query_timeout", "read_timeout":
		status = http.StatusGatewayTimeout
	case "resolve_failed", "dns_error", "scan_failed", "plugin_exec_failed",
		"connect_failed", "connection_refused", "no_route", "unreachable",
		"probe_failed", "read_failed", "write_failed", "socket_error", "ping_failed":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, re.Code, re.Message)
}

func writeProcNetErr(w http.ResponseWriter, pne *procnet.Error) {
	status := http.StatusBadRequest
	switch pne.Code {
	case "unsupported_runtime":
		status = http.StatusForbidden
	case "collect_failed", "decode_failed":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, pne.Code, pne.Message)
}

func writeHTTPRepeaterErr(w http.ResponseWriter, hre *httprepeater.Error) {
	status := http.StatusBadRequest
	switch hre.Code {
	case "net_disabled", "com_unavailable", "unsupported_runtime":
		status = http.StatusForbidden
	case "payload_too_large":
		status = http.StatusRequestEntityTooLarge
	case "timeout":
		status = http.StatusGatewayTimeout
	case "tls_failed", "request_failed", "decode_failed", "empty_response", "plugin_exec_failed":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, hre.Code, hre.Message)
}

func writeHTTPDownloadErr(w http.ResponseWriter, hde *httpdownload.Error) {
	status := http.StatusBadRequest
	switch hde.Code {
	case httpdownload.CodeUnsupportedRuntime, httpdownload.CodeUnsupportedFeature,
		httpdownload.CodePermissionDenied, httpdownload.CodePathOutsideRoots,
		httpdownload.CodeAllowedRootsRequired:
		status = http.StatusForbidden
	case httpdownload.CodeTaskNotFound, httpdownload.CodePathNotFound:
		status = http.StatusNotFound
	case httpdownload.CodeTaskInProgress, httpdownload.CodeAlreadyExists, httpdownload.CodeTooManyTasks:
		status = http.StatusConflict
	case httpdownload.CodeMaxBytesExceeded, httpdownload.CodeChecksumMismatch,
		httpdownload.CodeResumeInvalidated, httpdownload.CodeRedirectLimit:
		status = http.StatusUnprocessableEntity
	case httpdownload.CodeNetworkError, httpdownload.CodeTLSFailed,
		httpdownload.CodeProxyConnectFailed, httpdownload.CodeHTTPStatusError:
		status = http.StatusBadGateway
	case httpdownload.CodeTimeout:
		status = http.StatusGatewayTimeout
	case httpdownload.CodeIOError:
		status = http.StatusInternalServerError
	}
	if hde.HTTPStatus > 0 || hde.Location != "" || len(hde.Headers) > 0 {
		body := map[string]any{
			"error_code":    hde.Code,
			"error_message": hde.Message,
		}
		if hde.HTTPStatus > 0 {
			body["http_status"] = hde.HTTPStatus
		}
		if hde.Location != "" {
			body["location"] = hde.Location
		}
		if len(hde.Headers) > 0 {
			body["headers"] = hde.Headers
		}
		writeJSON(w, status, body)
		return
	}
	writeErrCode(w, status, hde.Code, hde.Message)
}

func writeContainerAndExecErr(w http.ResponseWriter, err error) bool {
	if jce, ok := errors.AsType[*javacontainer.Error](err); ok {
		writeJavaContainerErr(w, jce)
		return true
	}
	if dge, ok := errors.AsType[*dotnetgen.Error](err); ok {
		payload := map[string]any{
			"error_code":    dge.Code,
			"error_message": dge.Message,
		}
		if strings.TrimSpace(dge.Field) != "" {
			payload["field"] = dge.Field
		}
		writeJSON(w, http.StatusBadRequest, payload)
		return true
	}
	if dce, ok := errors.AsType[*dotnetcontainer.Error](err); ok {
		writeDotNetContainerErr(w, dce)
		return true
	}
	if jee, ok := errors.AsType[*javaexec.Error](err); ok {
		writeJavaExecErr(w, jee)
		return true
	}
	if lae, ok := errors.AsType[*linuxaudit.Error](err); ok {
		writeLinuxAuditErr(w, lae)
		return true
	}
	if dne, ok := errors.AsType[*dotnetexec.Error](err); ok {
		writeDotNetExecErr(w, dne)
		return true
	}
	if jie, ok := errors.AsType[*javainspector.Error](err); ok {
		writeJavaInspectorErr(w, jie)
		return true
	}
	if dbe, ok := errors.AsType[*dbmanager.Error](err); ok {
		writeDBManagerErr(w, dbe)
		return true
	}
	return false
}

func writeJavaContainerErr(w http.ResponseWriter, jce *javacontainer.Error) {
	status := http.StatusBadRequest
	switch jce.Code {
	case "unsupported_runtime":
		status = http.StatusBadRequest
	case "cannot_remove_basic_valve", "cannot_remove_active_endpoint", "unsupported_operation", "container_not_detected":
		status = http.StatusConflict
	case "component_not_found":
		status = http.StatusNotFound
	case "decode_failed", "remove_failed", "reaggregate_failed", "container_error":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, jce.Code, jce.Message)
}

func writeDotNetContainerErr(w http.ResponseWriter, dce *dotnetcontainer.Error) {
	status := http.StatusBadGateway
	switch dce.Code {
	case "invalid_input", "invalid_type", "unsupported_container_type", "invalid_scope", "unsupported_runtime":
		status = http.StatusBadRequest
	case "component_not_found":
		status = http.StatusNotFound
	case "immutable_component", "protected_component", "active_connector_component", "unsupported_operation", "container_not_detected":
		status = http.StatusConflict
	case "decode_failed", "remove_failed", "reaggregate_failed", "container_error":
		status = http.StatusBadGateway
	}
	payload := map[string]any{
		"error_code":    dce.Code,
		"error_message": dce.Message,
	}
	if strings.TrimSpace(dce.RollbackGuide) != "" {
		payload["rollback_guide"] = dce.RollbackGuide
	}
	writeJSON(w, status, payload)
}

func writeLinuxAuditErr(w http.ResponseWriter, lae *linuxaudit.Error) {
	status := http.StatusUnprocessableEntity
	switch lae.Code {
	case "invalid_input", "invalid_argument":
		status = http.StatusBadRequest
	case "unsupported_platform", "unsupported_runtime":
		status = http.StatusForbidden
	case "not_found":
		status = http.StatusNotFound
	case "timeout":
		status = http.StatusGatewayTimeout
	case "plugin_exec_failed", "audit_failed", "decode_failed":
		status = http.StatusBadGateway
	}
	writeErrCode(w, status, lae.Code, lae.Message)
}

func writeDBManagerErr(w http.ResponseWriter, dbe *dbmanager.Error) {
	status := http.StatusBadGateway
	switch dbe.Code {
	case dbmanager.CodeInvalidArgument, dbmanager.CodeSQLSyntaxError, dbmanager.CodeEngineUnsupported, dbmanager.CodeCapabilityUnsupported:
		status = http.StatusBadRequest
	case dbmanager.CodeConnectionNotFound, dbmanager.CodeObjectNotFound, dbmanager.CodeCursorNotFound, dbmanager.CodeSessionNotFound:
		status = http.StatusNotFound
	case dbmanager.CodePermissionDenied, dbmanager.CodeReadOnlyViolation, dbmanager.CodePathOutsideAllowedRoots, dbmanager.CodeAuthFailed:
		status = http.StatusForbidden
	case dbmanager.CodeConstraintViolation, dbmanager.CodeTransactionConflict, dbmanager.CodeTransactionStateError,
		dbmanager.CodeWorkerAffinityLost, dbmanager.CodeCursorExpired, dbmanager.CodeSessionExpired:
		status = http.StatusConflict
	case dbmanager.CodePayloadExceedsCarrier, dbmanager.CodeResultTooLarge:
		status = http.StatusRequestEntityTooLarge
	case dbmanager.CodeTimeout:
		status = http.StatusGatewayTimeout
	case dbmanager.CodeCancelled, dbmanager.CodeExportCancelled:
		status = http.StatusConflict
	case dbmanager.CodeDriverMissing, dbmanager.CodeDriverLoadFailed, dbmanager.CodeDriverJVMIncompatible,
		dbmanager.CodeDriverNativeLoadFailed, dbmanager.CodeDriverNativeAlreadyLoaded,
		dbmanager.CodeProviderMissing, dbmanager.CodeCLIMissing, dbmanager.CodeConnectFailed,
		dbmanager.CodeTLSFailed, dbmanager.CodeConnectionLost, dbmanager.CodeExportFailed, dbmanager.CodeExecFailed:
		status = http.StatusBadGateway
	}
	body := map[string]any{
		"error_code":    dbe.Code,
		"error_message": dbe.Message,
	}
	if dbe.SQLState != "" {
		body["sql_state"] = dbe.SQLState
	}
	if dbe.VendorCode != "" {
		body["vendor_code"] = dbe.VendorCode
	}
	if dbe.FailedIndex != nil {
		body["failed_index"] = *dbe.FailedIndex
	}
	if len(dbe.Details) > 0 {
		body["details"] = dbe.Details
	}
	writeJSON(w, status, body)
}

func writeSessionErr(w http.ResponseWriter, err error) bool {
	if se, ok := errors.AsType[*session.SessionError](err); ok {
		status := http.StatusConflict
		if se.Code == session.ErrCodeCapabilityUnsupported || se.Code == session.ErrCodeStreamUnsupported {
			status = http.StatusBadRequest
		}
		writeErrCode(w, status, se.Code, se.Error())
		return true
	}
	if pe, ok := errors.AsType[*session.PluginError](err); ok {
		writeErrCode(w, http.StatusBadGateway, pe.Code, pe.Error())
		return true
	}
	return false
}

func writeSentinelErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, tunnelproxy.ErrListenConflict):
		writeErrCode(w, http.StatusConflict, "tunnel_proxy_listen_conflict", err.Error())
	case errors.Is(err, tunnelproxy.ErrInvalidListenHost), errors.Is(err, tunnelproxy.ErrInvalidConfig):
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, store.ErrProxyConflict):
		writeErrCode(w, http.StatusBadRequest, tunnel.CodeProxyConflict, err.Error())
	case errors.Is(err, app.ErrInvalidInput):
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, app.ErrSiteRevoked):
		writeErrCode(w, http.StatusForbidden, "site_revoked", err.Error())
	case errors.Is(err, javagen.ErrUnavailable):
		writeErrCode(w, http.StatusServiceUnavailable, "javagen_unavailable", err.Error())
	case errors.Is(err, javagen.ErrTimeout):
		writeErrCode(w, http.StatusGatewayTimeout, "javagen_timeout", err.Error())
	case errors.Is(err, javagen.ErrIntegrity):
		writeErrCode(w, http.StatusInternalServerError, "javagen_integrity_error", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeErrCode(w, http.StatusGatewayTimeout, "timeout", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeErrCode(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, store.ErrTrafficProfileInUse):
		writeErrCode(w, http.StatusConflict, "traffic_profile_in_use", err.Error())
	case errors.Is(err, store.ErrRelayPipelineInUse):
		writeErrCode(w, http.StatusConflict, "relay_pipeline_in_use", err.Error())
	case errors.Is(err, store.ErrBuiltinRelayPipeline):
		writeErrCode(w, http.StatusForbidden, "access_denied", err.Error())
	case errors.Is(err, store.ErrConflict):
		writeErrCode(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, app.ErrSiteArchived):
		writeErrCode(w, http.StatusConflict, "site_archived", err.Error())
	case errors.Is(err, app.ErrMCPKeyNotConfigured):
		writeErrCode(w, http.StatusPreconditionFailed, "mcp_key_not_configured", err.Error())
	case errors.Is(err, app.ErrPluginNotAuthorized):
		writeErrCode(w, http.StatusForbidden, "authorization_required", err.Error())
	case errors.Is(err, app.ErrPluginAuthExpired):
		writeErrCode(w, http.StatusForbidden, "authorization_expired", err.Error())
	case errors.Is(err, app.ErrCredentialMissing):
		writeErrCode(w, http.StatusPreconditionFailed, "credential_missing", err.Error())
	case errors.Is(err, app.ErrCredentialUnbound):
		writeErrCode(w, http.StatusPreconditionFailed, "credential_unbound", err.Error())
	case errors.Is(err, store.ErrAlreadyRunning):
		writeErrCode(w, http.StatusConflict, "already_running", err.Error())
	case errors.Is(err, store.ErrIdempotencyClash):
		writeErrCode(w, http.StatusConflict, "idempotency_conflict", err.Error())
	case errors.Is(err, app.ErrAccessDenied):
		writeErrCode(w, http.StatusForbidden, "access_denied", err.Error())
	default:
		writeErrCode(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
