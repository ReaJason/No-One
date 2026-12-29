package dbmanager

import (
	"fmt"
	"strings"
)

const (
	CodeInvalidArgument           = "invalid_argument"
	CodeConnectionNotFound        = "connection_not_found"
	CodeEngineUnsupported         = "engine_unsupported"
	CodeDriverMissing             = "driver_missing"
	CodeDriverLoadFailed          = "driver_load_failed"
	CodeDriverJVMIncompatible     = "driver_jvm_incompatible"
	CodeDriverNativeLoadFailed    = "driver_native_load_failed"
	CodeDriverNativeAlreadyLoaded = "driver_native_already_loaded"
	CodeProviderMissing           = "provider_missing"
	CodeCLIMissing                = "cli_missing"
	CodeConnectFailed             = "connect_failed"
	CodeAuthFailed                = "auth_failed"
	CodeTLSFailed                 = "tls_failed"
	CodeTimeout                   = "timeout"
	CodeCancelled                 = "cancelled"
	CodeConnectionLost            = "connection_lost"
	CodeWorkerAffinityLost        = "worker_affinity_lost"
	CodePayloadExceedsCarrier     = "payload_exceeds_carrier_limit"
	CodeSQLSyntaxError            = "sql_syntax_error"
	CodePermissionDenied          = "permission_denied"
	CodeObjectNotFound            = "object_not_found"
	CodeConstraintViolation       = "constraint_violation"
	CodeTransactionConflict       = "transaction_conflict"
	CodeTransactionStateError     = "transaction_state_error"
	CodeReadOnlyViolation         = "read_only_violation"
	CodeResultTooLarge            = "result_too_large"
	CodeCellTruncated             = "cell_truncated"
	CodeCursorNotFound            = "cursor_not_found"
	CodeCursorExpired             = "cursor_expired"
	CodeSessionNotFound           = "session_not_found"
	CodeSessionExpired            = "session_expired"
	CodeCapabilityUnsupported     = "capability_unsupported"
	CodeExportFailed              = "export_failed"
	CodeExportCancelled           = "export_cancelled"
	CodePathOutsideAllowedRoots   = "path_outside_allowed_roots"
	CodeExecFailed                = "exec_failed"
)

type Error struct {
	Code        string         `json:"error_code"`
	Message     string         `json:"error_message"`
	SQLState    string         `json:"sql_state,omitempty"`
	VendorCode  string         `json:"vendor_code,omitempty"`
	FailedIndex *int           `json:"failed_index,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func NewError(code, msg string) *Error {
	return &Error{Code: code, Message: msg}
}

var knownErrorCodes = map[string]bool{
	CodeInvalidArgument:           true,
	CodeConnectionNotFound:        true,
	CodeEngineUnsupported:         true,
	CodeDriverMissing:             true,
	CodeDriverLoadFailed:          true,
	CodeDriverJVMIncompatible:     true,
	CodeDriverNativeLoadFailed:    true,
	CodeDriverNativeAlreadyLoaded: true,
	CodeProviderMissing:           true,
	CodeCLIMissing:                true,
	CodeConnectFailed:             true,
	CodeAuthFailed:                true,
	CodeTLSFailed:                 true,
	CodeTimeout:                   true,
	CodeCancelled:                 true,
	CodeConnectionLost:            true,
	CodeWorkerAffinityLost:        true,
	CodePayloadExceedsCarrier:     true,
	CodeSQLSyntaxError:            true,
	CodePermissionDenied:          true,
	CodeObjectNotFound:            true,
	CodeConstraintViolation:       true,
	CodeTransactionConflict:       true,
	CodeTransactionStateError:     true,
	CodeReadOnlyViolation:         true,
	CodeResultTooLarge:            true,
	CodeCellTruncated:             true,
	CodeCursorNotFound:            true,
	CodeCursorExpired:             true,
	CodeSessionNotFound:           true,
	CodeSessionExpired:            true,
	CodeCapabilityUnsupported:     true,
	CodeExportFailed:              true,
	CodeExportCancelled:           true,
	CodePathOutsideAllowedRoots:   true,
	CodeExecFailed:                true,
}

// ClassifyError maps plugin error codes, SQLSTATE values, vendor error codes, and
// driver messages into stable NoOne database error codes while preserving raw details verbatim.
func ClassifyError(pluginCode, msg, sqlState, vendorCode string) *Error {
	code := strings.TrimSpace(pluginCode)
	sqlState = strings.TrimSpace(sqlState)
	vendorCode = strings.TrimSpace(vendorCode)
	lowerMsg := strings.ToLower(msg)
	upperState := strings.ToUpper(sqlState)
	upperVendor := strings.ToUpper(vendorCode)

	out := &Error{
		Code:       code,
		Message:    msg,
		SQLState:   sqlState,
		VendorCode: vendorCode,
	}

	// Reclassify coarse sql_syntax_error/exec_failed when SQLSTATE/vendor indicates a data-type or argument mismatch.
	if code == "" || code == CodeExecFailed || code == CodeSQLSyntaxError {
		if upperState == "42804" || upperState == "42883" || upperState == "42846" ||
			strings.HasPrefix(upperState, "22") || upperVendor == "1366" {
			out.Code = CodeInvalidArgument
			return out
		}
	}

	// Reclassify JDBC character encoding and RSA public key retrieval errors before knownErrorCodes short-circuit.
	if upperState == "S1009" || strings.Contains(lowerMsg, "unsupported character encoding") {
		out.Code = CodeInvalidArgument
		return out
	}
	if strings.Contains(lowerMsg, "public key retrieval is not allowed") {
		out.Code = CodeAuthFailed
		return out
	}

	// Preserve specific non-generic plugin error codes directly unless SQLSTATE/vendor gives a sharper classification.
	if knownErrorCodes[code] && code != CodeExecFailed {
		return out
	}

	// 1. Driver / JVM / Native / Provider / CLI errors from message
	switch {
	case strings.Contains(lowerMsg, "already loaded in another classloader"):
		out.Code = CodeDriverNativeAlreadyLoaded
		return out
	case strings.Contains(lowerMsg, "not sequoia compliant") ||
		strings.Contains(lowerMsg, "unsupportedclassversionerror") ||
		strings.Contains(lowerMsg, "compiled by a more recent version of the java runtime"):
		out.Code = CodeDriverJVMIncompatible
		return out
	case strings.Contains(lowerMsg, "unsatisfiedlinkerror") ||
		strings.Contains(lowerMsg, "failed to load native library"):
		out.Code = CodeDriverNativeLoadFailed
		return out
	case upperState == "IM002" || upperVendor == "3706" ||
		strings.Contains(lowerMsg, "provider cannot be found") ||
		strings.Contains(lowerMsg, "data source name not found"):
		out.Code = CodeProviderMissing
		return out
	}

	// 2. Vendor codes & specific database driver errors (Oracle, MySQL, SQLite, SQL Server, H2)
	switch {
	case upperVendor == "26" || strings.Contains(lowerMsg, "sqlite_notadb") || strings.Contains(lowerMsg, "file is not a database"):
		out.Code = CodeConnectFailed
		return out
	case upperVendor == "1366":
		out.Code = CodeInvalidArgument
		return out
	case upperVendor == "1045" || strings.Contains(lowerMsg, "ora-01017") || strings.Contains(lowerMsg, "access denied for user"):
		out.Code = CodeAuthFailed
		return out
	case upperVendor == "1146" || strings.Contains(lowerMsg, "ora-00942") ||
		strings.Contains(lowerMsg, "no such table") || strings.Contains(lowerMsg, "no such column"):
		out.Code = CodeObjectNotFound
		return out
	case upperVendor == "1064" || upperVendor == "102" || upperVendor == "90022" ||
		upperState == "S0001" || upperState == "90022" ||
		strings.Contains(lowerMsg, "ora-00900") || strings.Contains(lowerMsg, "syntax error") ||
		strings.Contains(lowerMsg, "incorrect syntax near") || strings.Contains(lowerMsg, "incomplete input"):
		out.Code = CodeSQLSyntaxError
		return out
	case upperVendor == "1317" || strings.Contains(lowerMsg, "ora-01013") || strings.Contains(lowerMsg, "query execution was interrupted"):
		out.Code = CodeCancelled
		return out
	case upperVendor == "1213" || upperVendor == "1205" ||
		strings.Contains(lowerMsg, "sqlite_busy") || strings.Contains(lowerMsg, "sqlite_locked") ||
		strings.Contains(lowerMsg, "database is locked") || strings.Contains(lowerMsg, "deadlock"):
		out.Code = CodeTransactionConflict
		return out
	case upperVendor == "1062" || upperVendor == "1451" || upperVendor == "1452" ||
		strings.Contains(lowerMsg, "ora-00001") || strings.Contains(lowerMsg, "ora-02291") ||
		strings.Contains(lowerMsg, "ora-02292") || strings.Contains(lowerMsg, "ora-12899") ||
		strings.Contains(lowerMsg, "sqlite_constraint") || strings.Contains(lowerMsg, "constraint failed"):
		out.Code = CodeConstraintViolation
		return out
	case strings.Contains(lowerMsg, "sqlite_readonly") || strings.Contains(lowerMsg, "attempt to write a readonly database"):
		out.Code = CodeReadOnlyViolation
		return out
	case strings.Contains(lowerMsg, "sqlite_auth"):
		out.Code = CodePermissionDenied
		return out
	}

	// 3. SQLSTATE classes and exact codes
	switch upperState {
	case "42501":
		out.Code = CodePermissionDenied
		return out
	case "42P01", "42703", "42S02", "42S22":
		out.Code = CodeObjectNotFound
		return out
	case "42804", "42883", "42846":
		out.Code = CodeInvalidArgument
		return out
	case "42601", "42X01", "42581":
		out.Code = CodeSQLSyntaxError
		return out
	case "40001", "40P01", "55P03":
		out.Code = CodeTransactionConflict
		return out
	case "57014":
		out.Code = CodeCancelled
		return out
	case "HYT00", "HYT01":
		out.Code = CodeTimeout
		return out
	case "25006":
		out.Code = CodeReadOnlyViolation
		return out
	case "25P02", "25000", "25001":
		out.Code = CodeTransactionStateError
		return out
	}

	if len(upperState) >= 2 {
		switch upperState[:2] {
		case "08":
			if strings.Contains(lowerMsg, "lost") || strings.Contains(lowerMsg, "closed") || strings.Contains(lowerMsg, "broken pipe") || strings.Contains(lowerMsg, "eof") {
				out.Code = CodeConnectionLost
			} else {
				out.Code = CodeConnectFailed
			}
			return out
		case "22":
			out.Code = CodeInvalidArgument
			return out
		case "28":
			out.Code = CodeAuthFailed
			return out
		case "23":
			out.Code = CodeConstraintViolation
			return out
		case "40":
			out.Code = CodeTransactionConflict
			return out
		case "42":
			out.Code = CodeSQLSyntaxError
			return out
		}
	}

	// 4. Generic message fallbacks
	switch {
	case strings.Contains(lowerMsg, "ssl") || strings.Contains(lowerMsg, "tls") || strings.Contains(lowerMsg, "certificate") || strings.Contains(lowerMsg, "pkix"):
		out.Code = CodeTLSFailed
	case strings.Contains(lowerMsg, "password authentication failed") || strings.Contains(lowerMsg, "authentication failed") || strings.Contains(lowerMsg, "invalid username/password"):
		out.Code = CodeAuthFailed
	case strings.Contains(lowerMsg, "timeout") || strings.Contains(lowerMsg, "timed out"):
		out.Code = CodeTimeout
	case strings.Contains(lowerMsg, "cancel"):
		out.Code = CodeCancelled
	case strings.Contains(lowerMsg, "connection refused") || strings.Contains(lowerMsg, "no route to host") || strings.Contains(lowerMsg, "unknown host"):
		out.Code = CodeConnectFailed
	case strings.Contains(lowerMsg, "permission denied") || strings.Contains(lowerMsg, "insufficient privileges"):
		out.Code = CodePermissionDenied
	case out.Code == "":
		out.Code = CodeExecFailed
	}
	return out
}
