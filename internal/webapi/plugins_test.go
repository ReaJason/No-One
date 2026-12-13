package webapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/javaclass"
	"noone/internal/nnep"
	"noone/internal/secrets"
)

func newSiteWithLocalNNEPServer(
	t *testing.T,
	svc *app.Service,
	handler func(keys nnep.DerivedKeys, hdr nnep.Header, req map[string][]byte) (map[string][]byte, error),
) (string, string) {
	t.Helper()
	psk, err := secrets.GeneratePSK()
	if err != nil {
		t.Fatalf("GeneratePSK: %v", err)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		now := uint32(time.Now().Unix())
		hdr, reqKV, err := nnep.UnpackFrame(keys, false, body, now)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		respKV, err := handler(keys, hdr, reqKV)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		wire, err := nnep.PackFrame(keys, true, respKV, now, &hdr.Nonce)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(ts.Close)

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Local-NNEP-Site",
		Runtime:  "nodejs",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	return site.ID, ts.URL
}

func TestPluginAPILifecycleAndArchivedGuard(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	type stagedPlugin struct {
		ver  string
		size int
		hits int
		sha  string
	}
	staged := map[string]*stagedPlugin{}

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ nnep.DerivedKeys, _ nnep.Header, req map[string][]byte) (map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		switch string(req["op"]) {
		case nnep.OpPluginLoad:
			id := string(req["plugin_id"])
			ver := string(req["plugin_ver"])
			payload := req["payload"]
			sum := sha256.Sum256(payload)
			staged[id] = &stagedPlugin{
				ver:  ver,
				size: len(payload),
				hits: 0,
				sha:  hex.EncodeToString(sum[:]),
			}
			return map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(nnep.CacheModeVMContext),
			}, nil
		case nnep.OpPluginList:
			var lines []string
			totalBytes := 0
			for id, p := range staged {
				totalBytes += p.size
				lines = append(lines, fmt.Sprintf("%s\t%s\t%d\t%d\t%s", id, p.ver, p.size, p.hits, p.sha))
			}
			return map[string][]byte{
				"status":            []byte("ok"),
				"runtime":           []byte("node"),
				"cache_mode":        []byte(nnep.CacheModeVMContext),
				"cache_count":       []byte(fmt.Sprintf("%d", len(staged))),
				"cache_cap":         []byte("16"),
				"cache_bytes":       []byte(fmt.Sprintf("%d", totalBytes)),
				"cache_max_bytes":   []byte("1048576"),
				"max_payload_bytes": []byte("262144"),
				"plugins":           []byte(strings.Join(lines, "\n")),
			}, nil
		case nnep.OpPluginExec:
			id := string(req["plugin_id"])
			p, ok := staged[id]
			if !ok {
				return map[string][]byte{
					"status":     []byte("error"),
					"error":      []byte(nnep.ErrCodePluginNotFound),
					"runtime":    []byte("node"),
					"cache_mode": []byte(nnep.CacheModeVMContext),
				}, nil
			}
			p.hits++
			args, _ := nnep.DecodeKV(req["args"])
			resBytes, _ := nnep.EncodeKV(map[string][]byte{
				"ok":   []byte("1"),
				"echo": args["msg"],
			})
			return map[string][]byte{
				"status":      []byte("ok"),
				"runtime":     []byte("node"),
				"cache_mode":  []byte(nnep.CacheModeVMContext),
				"cache_hit":   []byte("1"),
				"duration_ms": []byte("7"),
				"result":      resBytes,
			}, nil
		case nnep.OpPluginUnload:
			id := string(req["plugin_id"])
			if id == "*" {
				staged = map[string]*stagedPlugin{}
			} else {
				delete(staged, id)
			}
			return map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(nnep.CacheModeVMContext),
			}, nil
		default:
			return map[string][]byte{"status": []byte("error"), "error": []byte("unknown_op")}, nil
		}
	})

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, rdr)
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Load custom plugin
	loadRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/load", map[string]any{
		"plugin_id":      "custom.echo",
		"plugin_ver":     "1.0.0",
		"payload_base64": base64.StdEncoding.EncodeToString([]byte("module.exports = () => {};")),
	})
	if loadRec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/load = %d body=%s", loadRec.Code, loadRec.Body.String())
	}

	// 2. List plugins -> contains custom.echo
	listRec := doReq(http.MethodGet, "/api/sites/"+siteID+"/plugins", nil)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "custom.echo") {
		t.Fatalf("GET /plugins = %d body=%s", listRec.Code, listRec.Body.String())
	}

	// 3. Exec loaded plugin
	execRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/exec", map[string]any{
		"plugin_id":  "custom.echo",
		"plugin_ver": "1.0.0",
		"args":       map[string]string{"msg": "ping-plugin"},
	})
	if execRec.Code != http.StatusOK || !strings.Contains(execRec.Body.String(), "ping-plugin") {
		t.Fatalf("POST /plugins/exec = %d body=%s", execRec.Code, execRec.Body.String())
	}

	// 4. Unload plugin and verify subsequent exec fails
	unloadRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/unload", map[string]any{
		"plugin_id": "custom.echo",
	})
	if unloadRec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/unload = %d body=%s", unloadRec.Code, unloadRec.Body.String())
	}
	missingExecRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/exec", map[string]any{
		"plugin_id":  "custom.echo",
		"plugin_ver": "1.0.0",
	})
	if missingExecRec.Code != http.StatusBadGateway {
		t.Fatalf("exec unloaded plugin = %d, want 502 (body=%s)", missingExecRec.Code, missingExecRec.Body.String())
	}

	// 5. Archived site blocks all plugin endpoints with 409 site_archived
	if _, err := svc.ArchiveSite(context.Background(), siteID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/sites/" + siteID + "/plugins", nil},
		{http.MethodPost, "/api/sites/" + siteID + "/plugins/load", map[string]any{"plugin_id": "x", "payload_base64": "YWJj"}},
		{http.MethodPost, "/api/sites/" + siteID + "/plugins/exec", map[string]any{"plugin_id": "x"}},
		{http.MethodPost, "/api/sites/" + siteID + "/plugins/unload", map[string]any{"plugin_id": "x"}},
	} {
		rec := doReq(tc.method, tc.path, tc.body)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s %s on archived site = %d, want 409 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestJavaBuiltinPluginPayloadsUseRandomPluginClassNames(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	var receivedClasses []string
	var receivedSHAs []string

	psk, err := secrets.GeneratePSK()
	if err != nil {
		t.Fatalf("GeneratePSK: %v", err)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		now := uint32(time.Now().Unix())
		hdr, reqKV, err := nnep.UnpackFrame(keys, false, body, now)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var respKV map[string][]byte
		switch string(reqKV["op"]) {
		case nnep.OpPluginLoad:
			payload := reqKV["payload"]
			clsName, err := javaclass.ReadClassName(payload)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			sum := sha256.Sum256(payload)
			mu.Lock()
			receivedClasses = append(receivedClasses, clsName)
			receivedSHAs = append(receivedSHAs, hex.EncodeToString(sum[:]))
			mu.Unlock()
			respKV = map[string][]byte{
				"status":         []byte("ok"),
				"runtime":        []byte("java 17"),
				"plugin_id":      reqKV["plugin_id"],
				"plugin_ver":     reqKV["plugin_ver"],
				"already_loaded": []byte("0"),
			}
		case nnep.OpPluginUnload:
			respKV = map[string][]byte{
				"status":   []byte("ok"),
				"runtime":  []byte("java 17"),
				"unloaded": []byte("1"),
			}
		default:
			respKV = map[string][]byte{"status": []byte("error"), "error": []byte("unknown_op")}
		}
		wire, _ := nnep.PackFrame(keys, true, respKV, now, &hdr.Nonce)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(ts.Close)

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Java-Plugin-Random-Site",
		Runtime:  "java",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(b))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Load fs.manager twice before unload -> same randomized plugin class reused for session idempotency
	for i := range 2 {
		rec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": "fs.manager"})
		if rec.Code != http.StatusOK {
			t.Fatalf("load #%d = %d body=%s", i+1, rec.Code, rec.Body.String())
		}
	}

	// 2. Unload fs.manager, then load again -> fresh randomized plugin class sampled
	unloadRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/unload", map[string]any{"plugin_id": "fs.manager"})
	if unloadRec.Code != http.StatusOK {
		t.Fatalf("unload = %d body=%s", unloadRec.Code, unloadRec.Body.String())
	}
	reloadRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": "fs.manager"})
	if reloadRec.Code != http.StatusOK {
		t.Fatalf("reload = %d body=%s", reloadRec.Code, reloadRec.Body.String())
	}

	// 3. Load diag.sys_info and cmd.exec -> also randomized *Plugin FQCNs
	for _, bid := range []string{"diag.sys_info", "cmd.exec"} {
		rec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": bid})
		if rec.Code != http.StatusOK {
			t.Fatalf("load %s = %d body=%s", bid, rec.Code, rec.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(receivedClasses) != 5 {
		t.Fatalf("received %d plugin loads, want 5", len(receivedClasses))
	}
	for i, cls := range receivedClasses {
		if !strings.HasSuffix(cls, "Plugin") || !strings.Contains(cls, ".") {
			t.Fatalf("load[%d] class = %q, want randomized *Plugin FQCN", i, cls)
		}
		if cls == "FsManagerPlugin" || cls == "DiagSysInfoPlugin" || cls == "CmdExecPlugin" {
			t.Fatalf("load[%d] retained fixed class name %q", i, cls)
		}
	}
	if receivedClasses[0] != receivedClasses[1] || receivedSHAs[0] != receivedSHAs[1] {
		t.Fatalf("expected session reuse before unload: got %q/%q vs %q/%q", receivedClasses[0], receivedSHAs[0], receivedClasses[1], receivedSHAs[1])
	}
	if receivedClasses[2] == receivedClasses[0] {
		t.Fatalf("expected fresh random plugin class after unload, got duplicate %q", receivedClasses[2])
	}
}
