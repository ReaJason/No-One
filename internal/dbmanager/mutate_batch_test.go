package dbmanager

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func setupStatefulBatchTestEnv(t testing.TB) (*Manager, *Connection, string) {
	t.Helper()
	ctx := context.Background()
	wsDir := t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	siteID := "site-batch-mut"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Batch Mutate Test",
		Runtime:       "java",
		PSKHex:        strings.Repeat("44", 32),
		CredentialRef: "key-batch",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, wsDir)
	t.Cleanup(func() { mgr.Close() })

	conn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:     "pg-batch",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "appdb",
		Schema:   "public",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	return mgr, conn, siteID
}

func makeStatefulOpenResponse(sid string) *InvokeResponse {
	rj, _ := json.Marshal(map[string]any{
		"kind": "ok",
		"server": map[string]any{
			"product": "PostgreSQL",
			"version": "16.0",
			"driver":  "org.postgresql.Driver",
		},
		"capabilities": map[string]any{
			"transactions_interactive": true,
			"transactions_batch":       true,
			"cursors":                  true,
			"cancel":                   true,
			"ddl_extract":              true,
			"binary_cells":             true,
			"read_only_session":        true,
			"structured_mutate":        true,
			"meta_fallback":            true,
		},
	})
	return &InvokeResponse{
		EndpointID:     [envelope.EndpointIDSize]byte{7},
		BootInstanceID: "boot-batch-1",
		Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": sid, "rj": rj},
	}
}

func TestStatefulMutateRowsBatchSingleRPC(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	const remoteSID = "remote-sid-batch-20"
	var (
		mu       sync.Mutex
		recorded []map[string]any
	)
	siteCtx := &SiteContext{
		SiteID:  siteID,
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				return makeStatefulOpenResponse(remoteSID), nil
			}
			mu.Lock()
			recorded = append(recorded, args)
			mu.Unlock()

			if act == "exec" {
				stList, _ := args["st"].([]any)
				results := make([]StatementResult, len(stList))
				for i := range stList {
					results[i] = StatementResult{
						Index:        i,
						Kind:         "update",
						AffectedRows: 1,
						ElapsedMS:    1,
					}
				}
				rj, _ := json.Marshal(map[string]any{
					"kind":          "batch",
					"affected_rows": len(stList),
					"results":       results,
				})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	for _, rowCount := range []int{20, 50} {
		mu.Lock()
		recorded = nil
		mu.Unlock()

		ops := make([]MutateOperation, rowCount)
		for i := range rowCount {
			ops[i] = MutateOperation{
				Op:          "update",
				Keys:        map[string]any{"id": i + 1},
				Values:      map[string]any{"name": fmt.Sprintf("user_%d", i+1)},
				ColumnTypes: map[string]string{"id": "int", "name": "text"},
			}
		}

		res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
			SessionID:  sessRes.SessionID,
			Table:      "users",
			Operations: ops,
		})
		if err != nil {
			t.Fatalf("MutateRows(%d rows): %v", rowCount, err)
		}
		if !res.OK || res.AffectedRows != int64(rowCount) || res.Applied != rowCount {
			t.Fatalf("MutateRows(%d rows) = %+v, want OK=true AffectedRows=%d Applied=%d", rowCount, res, rowCount, rowCount)
		}
		if len(res.Results) != rowCount {
			t.Fatalf("len(Results) = %d, want %d", len(res.Results), rowCount)
		}
		for i, sr := range res.Results {
			if sr.SQL == "" {
				t.Fatalf("Results[%d].SQL is empty, want preview SQL populated", i)
			}
		}

		mu.Lock()
		rpcCount := len(recorded)
		var firstCall map[string]any
		if rpcCount > 0 {
			firstCall = recorded[0]
		}
		mu.Unlock()

		if rpcCount != 1 {
			t.Fatalf("MutateRows(%d rows) issued %d plugin RPCs, want exactly 1", rowCount, rpcCount)
		}
		if got := ntlv.ScalarString(firstCall["a"]); got != "exec" {
			t.Fatalf("RPC action = %q, want exec", got)
		}
		if got := ntlv.ScalarString(firstCall["sid"]); got != remoteSID {
			t.Fatalf("RPC sid = %q, want %q", got, remoteSID)
		}
		if atomicVal, ok := firstCall["atomic"].(bool); !ok || !atomicVal {
			t.Fatalf("RPC atomic = %v, want true", firstCall["atomic"])
		}
		stList, ok := firstCall["st"].([]any)
		if !ok || len(stList) != rowCount {
			t.Fatalf("RPC st len = %d (ok=%v), want %d", len(stList), ok, rowCount)
		}
		boundsList, ok := firstCall["st_bounds"].([]any)
		if !ok || len(boundsList) != rowCount {
			t.Fatalf("RPC st_bounds len = %d (ok=%v), want %d", len(boundsList), ok, rowCount)
		}
	}

	hist, err := mgr.ListHistory(ctx, siteID, store.DatabaseQueryHistoryFilter{ConnectionID: conn.ID, Limit: 10})
	if err != nil {
		t.Fatalf("ListHistory: %v", err)
	}
	if len(hist) != 2 {
		t.Fatalf("history entries = %d, want 2 (1 per MutateRows call)", len(hist))
	}
}

func TestStatefulMutateRowsSingleRowKeepsParameterizedPath(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	const remoteSID = "remote-sid-single"
	var (
		mu        sync.Mutex
		execCalls []map[string]any
	)
	siteCtx := &SiteContext{
		SiteID:  siteID,
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				return makeStatefulOpenResponse(remoteSID), nil
			}
			if act == "exec" {
				mu.Lock()
				execCalls = append(execCalls, args)
				mu.Unlock()
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "delete", Keys: map[string]any{"id": 42}},
		},
	})
	if err != nil {
		t.Fatalf("MutateRows(1 row): %v", err)
	}
	if !res.OK || res.AffectedRows != 1 || res.Applied != 1 {
		t.Fatalf("MutateRows(1 row) = %+v, want OK=true AffectedRows=1 Applied=1", res)
	}
	if len(execCalls) != 1 {
		t.Fatalf("execCalls = %d, want 1", len(execCalls))
	}
	call := execCalls[0]
	if _, hasST := call["st"]; hasST {
		t.Fatalf("single-row stateful MutateRows unexpectedly sent batch st: %+v", call)
	}
	if ntlv.ScalarString(call["q"]) == "" {
		t.Fatalf("single-row stateful MutateRows missing q: %+v", call)
	}
	if pList, ok := call["p"].([]any); !ok || len(pList) != 1 {
		t.Fatalf("single-row stateful MutateRows params = %+v, want 1 bound param", call["p"])
	}
	if minAff, ok := asInt(call["min_aff"]); !ok || minAff != 1 {
		t.Fatalf("single-row stateful MutateRows min_aff = %v, want 1", call["min_aff"])
	}
	if maxAff, ok := asInt(call["max_aff"]); !ok || maxAff != 1 {
		t.Fatalf("single-row stateful MutateRows max_aff = %v, want 1", call["max_aff"])
	}
}

func TestStatefulMutateRowsBoundViolationInsideActiveTx(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	h := newRealSQLitePluginHarness(t)
	baseCtx := h.siteContext(siteID, "java")

	var (
		mu           sync.Mutex
		mutateExecs  int
		trackMutates bool
	)
	siteCtx := &SiteContext{
		SiteID:  baseCtx.SiteID,
		Runtime: baseCtx.Runtime,
		Invoke: func(ctx context.Context, args map[string]any, opts InvokeOptions) (*InvokeResponse, error) {
			mu.Lock()
			if trackMutates && ntlv.ScalarString(args["a"]) == "exec" {
				mutateExecs++
			}
			mu.Unlock()
			return baseCtx.Invoke(ctx, args, opts)
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	// Start an active outer transaction and write an outer row that must survive batch rollback.
	if _, err := mgr.Transaction(ctx, siteCtx, conn, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin"}); err != nil {
		t.Fatalf("Transaction begin: %v", err)
	}
	if _, err := mgr.Execute(ctx, siteCtx, conn, ExecuteRequest{
		SessionID: sessRes.SessionID,
		SQL:       `INSERT INTO "users" ("id", "email", "name") VALUES (50, 'outer@lab.local', 'OuterTxRow')`,
	}); err != nil {
		t.Fatalf("outer tx insert: %v", err)
	}

	mu.Lock()
	trackMutates = true
	mutateExecs = 0
	mu.Unlock()

	// Row 3 (index 2) deletes a non-existent row -> affected_rows=0 violates min_aff=1.
	mutRes, mutErr := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Schema:    "",
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 60, "email": "r0@lab.local", "name": "Row0"}},
			{Op: "insert", Values: map[string]any{"id": 61, "email": "r1@lab.local", "name": "Row1"}},
			{Op: "delete", Keys: map[string]any{"id": 99999}},
			{Op: "insert", Values: map[string]any{"id": 62, "email": "r3@lab.local", "name": "Row3"}},
		},
	})

	mu.Lock()
	trackMutates = false
	gotExecs := mutateExecs
	mu.Unlock()

	if gotExecs != 1 {
		t.Fatalf("batch mutate inside active tx issued %d exec RPCs, want 1", gotExecs)
	}
	if mutErr == nil {
		t.Fatal("expected error for bound violation on row 3")
	}
	dbErr, ok := errors.AsType[*Error](mutErr)
	if !ok || dbErr.Code != CodeConstraintViolation {
		t.Fatalf("mutErr = %v, want %s", mutErr, CodeConstraintViolation)
	}
	if mutRes == nil {
		t.Fatal("expected non-nil MutateResult on bound violation")
	}
	if mutRes.OK {
		t.Fatalf("mutRes.OK = true, want false")
	}
	if mutRes.FailedIndex == nil || *mutRes.FailedIndex != 2 {
		t.Fatalf("mutRes.FailedIndex = %v, want 2", mutRes.FailedIndex)
	}
	if mutRes.AffectedRows != 0 || mutRes.Applied != 0 {
		t.Fatalf("mutRes AffectedRows=%d Applied=%d, want 0 and 0", mutRes.AffectedRows, mutRes.Applied)
	}
	if mutRes.ErrorCode != CodeConstraintViolation || mutRes.ErrorMessage == "" {
		t.Fatalf("mutRes error metadata missing: %+v", mutRes)
	}
	if len(mutRes.PreviewSQL) != 4 {
		t.Fatalf("len(mutRes.PreviewSQL) = %d, want 4", len(mutRes.PreviewSQL))
	}

	// Outer transaction must still be active and committable.
	txAfter, err := mgr.Transaction(ctx, siteCtx, conn, TransactionRequest{SessionID: sessRes.SessionID, Op: "commit"})
	if err != nil || txAfter.Transaction != "none" {
		t.Fatalf("commit outer tx after batch savepoint rollback = %+v err=%v", txAfter, err)
	}

	// Outer row (id=50) must be present, while failed batch rows (60, 61, 62) must NOT exist.
	outerCheck, err := mgr.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   sessRes.SessionID,
		SQL:         "SELECT id FROM users WHERE id = 50",
		SkipHistory: true,
	})
	if err != nil || outerCheck.RowCount != 1 {
		t.Fatalf("outer tx row 50 missing after commit: %+v err=%v", outerCheck, err)
	}
	batchCheck, err := mgr.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID:   sessRes.SessionID,
		SQL:         "SELECT id FROM users WHERE id IN (60, 61, 62)",
		SkipHistory: true,
	})
	if err != nil || batchCheck.RowCount != 0 {
		t.Fatalf("failed batch rows leaked past savepoint rollback: %+v err=%v", batchCheck, err)
	}
}

func TestStatefulMutateRowsBinaryFallback(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	const remoteSID = "remote-sid-bin"
	rawBytes1 := []byte{0x00, 0xde, 0xad, 0xbe, 0xef, 0xff, 0x01, 0x27}
	rawBytes2 := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00}
	b64One := base64.StdEncoding.EncodeToString(rawBytes1)
	b64Two := base64.StdEncoding.EncodeToString(rawBytes2)

	var (
		mu             sync.Mutex
		sawBatchST     bool
		capturedBinary [][]byte
	)
	siteCtx := &SiteContext{
		SiteID:  siteID,
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				return makeStatefulOpenResponse(remoteSID), nil
			}
			if act == "exec" {
				mu.Lock()
				if _, ok := args["st"]; ok {
					sawBatchST = true
				}
				if pList, ok := args["p"].([]any); ok {
					for _, rawP := range pList {
						if pm, ok := rawP.(map[string]any); ok && ntlv.ScalarString(pm["k"]) == "binary" {
							decodedBytes, decErr := base64.StdEncoding.DecodeString(ntlv.ScalarString(pm["v"]))
							if decErr == nil {
								capturedBinary = append(capturedBinary, decodedBytes)
							}
						}
					}
				}
				mu.Unlock()
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "blobs",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 1, "payload": map[string]any{"$bin": b64One}}},
			{Op: "update", Keys: map[string]any{"id": 1}, Values: map[string]any{"payload": map[string]any{"$bin": b64Two}}},
		},
	})
	if err != nil {
		t.Fatalf("MutateRows(binary): %v", err)
	}
	if !res.OK || res.AffectedRows != 2 || res.Applied != 2 {
		t.Fatalf("MutateRows(binary) = %+v, want OK=true AffectedRows=2 Applied=2", res)
	}
	if sawBatchST {
		t.Fatal("binary mutation unexpectedly used batch st instead of parameterized fallback")
	}
	if len(capturedBinary) != 2 {
		t.Fatalf("captured %d binary bind params, want 2", len(capturedBinary))
	}
	if !bytes.Equal(capturedBinary[0], rawBytes1) {
		t.Fatalf("binary param 0 = %x, want %x", capturedBinary[0], rawBytes1)
	}
	if !bytes.Equal(capturedBinary[1], rawBytes2) {
		t.Fatalf("binary param 1 = %x, want %x", capturedBinary[1], rawBytes2)
	}
}

func TestStatefulMutateRowsSavepointCapabilityFallback(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	const remoteSID = "remote-sid-sp-fallback"
	var (
		mu        sync.Mutex
		actions   []string
		failSQLSP bool
	)
	siteCtx := &SiteContext{
		SiteID:  siteID,
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				return makeStatefulOpenResponse(remoteSID), nil
			}
			if act == "tx" {
				op := ntlv.ScalarString(args["op"])
				txState := "none"
				if op == "begin" {
					txState = "active"
				}
				rj, _ := json.Marshal(map[string]any{"kind": "ok", "session": map[string]any{"transaction": txState}})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			if act == "exec" {
				if _, hasST := args["st"]; hasST {
					mu.Lock()
					actions = append(actions, "batch_st")
					mu.Unlock()
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{7},
						BootInstanceID: "boot-batch-1",
						Data: map[string]any{
							"ok":            "0",
							"error_code":    CodeCapabilityUnsupported,
							"error_message": "cannot execute atomic batch inside active transaction: provider does not support savepoints",
						},
					}, nil
				}
				q := strings.TrimSpace(ntlv.ScalarString(args["q"]))
				upper := strings.ToUpper(q)
				mu.Lock()
				shouldFailSP := failSQLSP
				switch {
				case strings.HasPrefix(upper, "SAVEPOINT"):
					actions = append(actions, "sql_savepoint")
				case strings.HasPrefix(upper, "RELEASE SAVEPOINT"):
					actions = append(actions, "sql_release")
				default:
					actions = append(actions, "param_exec")
				}
				mu.Unlock()
				if shouldFailSP && strings.HasPrefix(upper, "SAVEPOINT") {
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{7},
						BootInstanceID: "boot-batch-1",
						Data: map[string]any{
							"ok":            "0",
							"error_code":    CodeCapabilityUnsupported,
							"error_message": "explicit SQL savepoints unsupported",
						},
					}, nil
				}
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	if _, err := mgr.Transaction(ctx, siteCtx, conn, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin"}); err != nil {
		t.Fatalf("Transaction begin: %v", err)
	}

	// Case 1: driver savepoint API returns capability_unsupported, explicit SQL savepoint fallback succeeds.
	res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 1, "name": "a"}},
			{Op: "insert", Values: map[string]any{"id": 2, "name": "b"}},
		},
	})
	if err != nil {
		t.Fatalf("MutateRows(savepoint fallback): %v", err)
	}
	if !res.OK || res.AffectedRows != 2 || res.Applied != 2 {
		t.Fatalf("MutateRows(savepoint fallback) = %+v, want OK=true AffectedRows=2 Applied=2", res)
	}
	wantSeq := "batch_st,sql_savepoint,param_exec,param_exec,sql_release"
	if got := strings.Join(actions, ","); got != wantSeq {
		t.Fatalf("fallback action sequence = %q, want %q", got, wantSeq)
	}

	// Case 2: if explicit SQL SAVEPOINT also fails, surface capability_unsupported without executing ops.
	mu.Lock()
	actions = nil
	failSQLSP = true
	mu.Unlock()
	if _, spErr := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 3, "name": "c"}},
			{Op: "insert", Values: map[string]any{"id": 4, "name": "d"}},
		},
	}); spErr == nil {
		t.Fatal("expected capability_unsupported when both driver and SQL savepoints fail")
	} else if dbErr, ok := errors.AsType[*Error](spErr); !ok || dbErr.Code != CodeCapabilityUnsupported {
		t.Fatalf("spErr = %v, want %s", spErr, CodeCapabilityUnsupported)
	}
	if got := strings.Join(actions, ","); got != "batch_st,sql_savepoint" {
		t.Fatalf("failed savepoint action sequence = %q, want %q", got, "batch_st,sql_savepoint")
	}
}

func TestStatefulMutateRowsCarrierBudgetFallback(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	const remoteSID = "remote-sid-carrier"
	headerProfile := &traffic.TrafficProfile{
		Request: traffic.RequestSpec{
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Data"},
			Encoding: traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Ack"},
			Encoding: traffic.EncodingBase64URL,
		},
	}

	var (
		mu         sync.Mutex
		sawBatchST bool
		paramExecs int
	)
	siteCtx := &SiteContext{
		SiteID:         siteID,
		Runtime:        "java",
		TrafficProfile: headerProfile,
		StreamUpgraded: false,
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				return makeStatefulOpenResponse(remoteSID), nil
			}
			if act == "exec" {
				mu.Lock()
				if _, ok := args["st"]; ok {
					sawBatchST = true
				} else {
					paramExecs++
				}
				mu.Unlock()
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	// 25 statements with ~180 bytes each (~4500 bytes raw, > 4096 encoded) exceed header carrier budget as one batch,
	// while each individual parameterized statement easily fits under 4096 bytes.
	ops := make([]MutateOperation, 25)
	payload := strings.Repeat("a", 150)
	for i := range ops {
		ops[i] = MutateOperation{
			Op:     "update",
			Keys:   map[string]any{"id": i + 1},
			Values: map[string]any{"bio": payload},
		}
	}

	res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID:  sessRes.SessionID,
		Table:      "users",
		Operations: ops,
	})
	if err != nil {
		t.Fatalf("MutateRows(non-body carrier fallback): %v", err)
	}
	if !res.OK || res.AffectedRows != 25 || res.Applied != 25 {
		t.Fatalf("MutateRows(non-body carrier fallback) = %+v, want OK=true AffectedRows=25 Applied=25", res)
	}
	if sawBatchST {
		t.Fatal("oversized non-body carrier batch unexpectedly sent batch st")
	}
	if paramExecs != 25 {
		t.Fatalf("paramExecs = %d, want 25", paramExecs)
	}
}

func TestStatefulMutateRowsOracleTemporalFallback(t *testing.T) {
	ctx := context.Background()
	mgr, _, siteID := setupStatefulBatchTestEnv(t)

	oraConn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:     "ora-batch",
		Engine:   EngineOracle,
		Host:     "127.0.0.1",
		Database: "ORCL",
		Schema:   "APP",
	})
	if err != nil {
		t.Fatalf("CreateConnection(oracle): %v", err)
	}

	const remoteSID = "remote-sid-ora-temporal"
	var (
		mu             sync.Mutex
		sawBatchST     bool
		capturedParams []map[string]any
	)
	siteCtx := &SiteContext{
		SiteID:  siteID,
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				rj, _ := json.Marshal(map[string]any{
					"kind": "ok",
					"server": map[string]any{
						"product": "Oracle",
						"version": "19c",
						"driver":  "oracle.jdbc.OracleDriver",
					},
					"capabilities": map[string]any{
						"transactions_interactive": true,
						"transactions_batch":       true,
						"structured_mutate":        true,
					},
				})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			if act == "exec" {
				mu.Lock()
				if _, ok := args["st"]; ok {
					sawBatchST = true
				}
				if pList, ok := args["p"].([]any); ok {
					for _, rawP := range pList {
						if pm, ok := rawP.(map[string]any); ok {
							capturedParams = append(capturedParams, pm)
						}
					}
				}
				mu.Unlock()
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, oraConn, false)
	if err != nil {
		t.Fatalf("OpenSession(oracle): %v", err)
	}

	res, err := mgr.MutateRows(ctx, siteCtx, oraConn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "EVENTS",
		Operations: []MutateOperation{
			{
				Op:     "insert",
				Values: map[string]any{"ID": 1, "EVENT_DATE": "2026-04-01", "CREATED_AT": "2026-04-01 12:30:45"},
				ColumnTypes: map[string]string{
					"ID":         "int",
					"EVENT_DATE": "date",
					"CREATED_AT": "timestamp",
				},
			},
			{
				Op:     "update",
				Keys:   map[string]any{"ID": 1},
				Values: map[string]any{"EVENT_DATE": "2026-04-02", "CREATED_AT": "2026-04-02 08:15:00"},
				ColumnTypes: map[string]string{
					"ID":         "int",
					"EVENT_DATE": "date",
					"CREATED_AT": "timestamp_tz",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("MutateRows(oracle temporal): %v", err)
	}
	if !res.OK || res.AffectedRows != 2 || res.Applied != 2 {
		t.Fatalf("MutateRows(oracle temporal) = %+v, want OK=true AffectedRows=2 Applied=2", res)
	}
	if sawBatchST {
		t.Fatal("Oracle temporal mutation unexpectedly used batch st instead of parameterized fallback")
	}

	var dateCount, tsCount int
	for _, pm := range capturedParams {
		switch ntlv.ScalarString(pm["k"]) {
		case "date":
			dateCount++
		case "timestamp":
			tsCount++
		}
	}
	if dateCount != 2 || tsCount != 2 {
		t.Fatalf("captured temporal params: date=%d timestamp=%d, want 2 and 2 (params=%+v)", dateCount, tsCount, capturedParams)
	}
}

func TestStatefulMutateRowsNulByteTextFallback(t *testing.T) {
	ctx := context.Background()
	mgr, pgConn, siteID := setupStatefulBatchTestEnv(t)

	mysqlConn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:     "mysql-batch",
		Engine:   EngineMySQL,
		Host:     "127.0.0.1",
		Database: "appdb",
	})
	if err != nil {
		t.Fatalf("CreateConnection(mysql): %v", err)
	}

	runCase := func(t *testing.T, conn *Connection, product, driver, remoteSID string) (sawBatchST bool) {
		t.Helper()
		var mu sync.Mutex
		siteCtx := &SiteContext{
			SiteID:  siteID,
			Runtime: "java",
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				act := ntlv.ScalarString(args["a"])
				if act == "open" {
					rj, _ := json.Marshal(map[string]any{
						"kind": "ok",
						"server": map[string]any{
							"product": product,
							"version": "1.0",
							"driver":  driver,
						},
						"capabilities": map[string]any{
							"transactions_interactive": true,
							"transactions_batch":       true,
							"structured_mutate":        true,
						},
					})
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{7},
						BootInstanceID: "boot-batch-1",
						Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
					}, nil
				}
				if act == "exec" {
					mu.Lock()
					if stList, ok := args["st"].([]any); ok {
						sawBatchST = true
						mu.Unlock()
						results := make([]StatementResult, len(stList))
						for i := range stList {
							results[i] = StatementResult{Index: i, Kind: "update", AffectedRows: 1}
						}
						rj, _ := json.Marshal(map[string]any{
							"kind":          "batch",
							"affected_rows": len(stList),
							"results":       results,
						})
						return &InvokeResponse{
							EndpointID:     [envelope.EndpointIDSize]byte{7},
							BootInstanceID: "boot-batch-1",
							Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
						}, nil
					}
					mu.Unlock()
					rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{7},
						BootInstanceID: "boot-batch-1",
						Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
					}, nil
				}
				rj, _ := json.Marshal(map[string]any{"kind": "ok"})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			},
		}
		sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
		if err != nil {
			t.Fatalf("OpenSession(%s): %v", conn.Engine, err)
		}
		res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
			SessionID: sessRes.SessionID,
			Table:     "notes",
			Operations: []MutateOperation{
				{Op: "insert", Values: map[string]any{"id": 1, "body": "abc\x00def"}, ColumnTypes: map[string]string{"id": "int", "body": "text"}},
				{Op: "insert", Values: map[string]any{"id": 2, "body": "plain"}, ColumnTypes: map[string]string{"id": "int", "body": "text"}},
			},
		})
		if err != nil || !res.OK || res.Applied != 2 {
			t.Fatalf("MutateRows(%s) = %+v err=%v", conn.Engine, res, err)
		}
		return sawBatchST
	}

	if runCase(t, pgConn, "PostgreSQL", "org.postgresql.Driver", "remote-sid-pg-nul") {
		t.Fatal("non-MySQL text containing NUL byte unexpectedly used batch st instead of parameterized fallback")
	}
	if !runCase(t, mysqlConn, "MySQL", "com.mysql.cj.jdbc.Driver", "remote-sid-mysql-nul") {
		t.Fatal("MySQL text containing NUL byte unexpectedly fell back instead of using escaped batch st")
	}
}

func TestStatefulMutateRowsActiveTxTransactionStateErrorMarksFailed(t *testing.T) {
	ctx := context.Background()
	mgr, conn, siteID := setupStatefulBatchTestEnv(t)

	const remoteSID = "remote-sid-tx-state-err"
	var (
		mu        sync.Mutex
		execCalls int
	)
	siteCtx := &SiteContext{
		SiteID:  siteID,
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			if act == "open" {
				return makeStatefulOpenResponse(remoteSID), nil
			}
			if act == "tx" {
				op := ntlv.ScalarString(args["op"])
				txState := "none"
				if op == "begin" {
					txState = "active"
				}
				rj, _ := json.Marshal(map[string]any{"kind": "ok", "session": map[string]any{"transaction": txState}})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			}
			if act == "exec" {
				mu.Lock()
				execCalls++
				mu.Unlock()
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data: map[string]any{
						"ok":            "0",
						"error_code":    CodeTransactionStateError,
						"error_message": "batch failed and savepoint rollback failed; outer transaction is aborted",
						"failed_index":  "1",
					},
				}, nil
			}
			rj, _ := json.Marshal(map[string]any{"kind": "ok"})
			return &InvokeResponse{
				EndpointID:     [envelope.EndpointIDSize]byte{7},
				BootInstanceID: "boot-batch-1",
				Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
			}, nil
		},
	}

	sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	if _, err := mgr.Transaction(ctx, siteCtx, conn, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin"}); err != nil {
		t.Fatalf("Transaction begin: %v", err)
	}

	mutRes, mutErr := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 1, "name": "a"}},
			{Op: "insert", Values: map[string]any{"id": 2, "name": "b"}},
		},
	})
	if mutErr == nil {
		t.Fatal("expected error when remote batch returns transaction_state_error")
	}
	dbErr, ok := errors.AsType[*Error](mutErr)
	if !ok || dbErr.Code != CodeTransactionStateError {
		t.Fatalf("mutErr = %v, want %s", mutErr, CodeTransactionStateError)
	}
	if mutRes == nil || mutRes.OK || mutRes.ErrorCode != CodeTransactionStateError {
		t.Fatalf("mutRes = %+v, want OK=false ErrorCode=%s", mutRes, CodeTransactionStateError)
	}

	// Verify in-memory session transaction state transitioned to "failed".
	mgr.mu.Lock()
	liveTx := mgr.sessions[sessRes.SessionID].Transaction
	mgr.mu.Unlock()
	if liveTx != "failed" {
		t.Fatalf("session transaction state = %q, want %q", liveTx, "failed")
	}

	// Subsequent mutation on the same session must be rejected locally without hitting the remote plugin.
	mu.Lock()
	callsBefore := execCalls
	mu.Unlock()
	_, secondErr := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 3, "name": "c"}},
		},
	})
	if secondErr == nil {
		t.Fatal("expected subsequent MutateRows on failed transaction to fail")
	}
	secondDBErr, ok := errors.AsType[*Error](secondErr)
	if !ok || secondDBErr.Code != CodeTransactionStateError {
		t.Fatalf("secondErr = %v, want %s", secondErr, CodeTransactionStateError)
	}
	mu.Lock()
	callsAfter := execCalls
	mu.Unlock()
	if callsAfter != callsBefore {
		t.Fatalf("subsequent MutateRows issued remote exec RPC (%d -> %d), want local rejection", callsBefore, callsAfter)
	}
}

func BenchmarkStatefulMutateRows50(b *testing.B) {
	ctx := context.Background()
	const (
		rowCount   = 50
		remoteSID  = "remote-sid-bench"
		rpcLatency = 100 * time.Microsecond
	)

	ops := make([]MutateOperation, rowCount)
	for i := range rowCount {
		ops[i] = MutateOperation{
			Op:          "update",
			Keys:        map[string]any{"id": i + 1},
			Values:      map[string]any{"name": fmt.Sprintf("bench_user_%d", i+1)},
			ColumnTypes: map[string]string{"id": "int", "name": "text"},
		}
	}

	newBenchSiteCtx := func(siteID string, rpcs *int64) *SiteContext {
		return &SiteContext{
			SiteID:  siteID,
			Runtime: "java",
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				act := ntlv.ScalarString(args["a"])
				if act == "open" {
					return makeStatefulOpenResponse(remoteSID), nil
				}
				*rpcs++
				time.Sleep(rpcLatency)
				if act == "exec" {
					if stList, ok := args["st"].([]any); ok && len(stList) > 0 {
						results := make([]StatementResult, len(stList))
						for i := range stList {
							results[i] = StatementResult{Index: i, Kind: "update", AffectedRows: 1}
						}
						rj, _ := json.Marshal(map[string]any{
							"kind":          "batch",
							"affected_rows": len(stList),
							"results":       results,
						})
						return &InvokeResponse{
							EndpointID:     [envelope.EndpointIDSize]byte{7},
							BootInstanceID: "boot-batch-1",
							Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
						}, nil
					}
					rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{7},
						BootInstanceID: "boot-batch-1",
						Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
					}, nil
				}
				rj, _ := json.Marshal(map[string]any{"kind": "ok"})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{7},
					BootInstanceID: "boot-batch-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": remoteSID, "rj": rj},
				}, nil
			},
		}
	}

	b.Run("batched_1_rpc", func(b *testing.B) {
		mgr, conn, siteID := setupStatefulBatchTestEnv(b)
		var totalRPCs int64
		siteCtx := newBenchSiteCtx(siteID, &totalRPCs)
		sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
		if err != nil {
			b.Fatalf("OpenSession: %v", err)
		}
		totalRPCs = 0
		b.ResetTimer()
		for range b.N {
			res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
				SessionID:  sessRes.SessionID,
				Table:      "users",
				Operations: ops,
			})
			if err != nil || !res.OK || res.Applied != rowCount {
				b.Fatalf("MutateRows failed: res=%+v err=%v", res, err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(totalRPCs)/float64(b.N), "rpcs/op")
	})

	b.Run("baseline_sequential_N_plus_2_rpcs", func(b *testing.B) {
		mgr, conn, siteID := setupStatefulBatchTestEnv(b)
		var totalRPCs int64
		siteCtx := newBenchSiteCtx(siteID, &totalRPCs)
		sessRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
		if err != nil {
			b.Fatalf("OpenSession: %v", err)
		}
		// Force the sequential parameterized loop using a binary bind value on row 0
		// to measure baseline N + 2 RPC dispatch (begin + 50 execs + commit = 52 RPCs).
		seqOps := make([]MutateOperation, rowCount)
		copy(seqOps, ops)
		seqOps[0] = MutateOperation{
			Op:          "update",
			Keys:        map[string]any{"id": 1},
			Values:      map[string]any{"name": map[string]any{"$bin": base64.StdEncoding.EncodeToString([]byte("bench_user_1"))}},
			ColumnTypes: map[string]string{"id": "int", "name": "binary"},
		}
		totalRPCs = 0
		b.ResetTimer()
		for range b.N {
			res, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
				SessionID:  sessRes.SessionID,
				Table:      "users",
				Operations: seqOps,
			})
			if err != nil || !res.OK || res.Applied != rowCount {
				b.Fatalf("MutateRows sequential failed: res=%+v err=%v", res, err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(totalRPCs)/float64(b.N), "rpcs/op")
	})
}
