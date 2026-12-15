package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"noone/internal/comm/sessiontest"
	"noone/internal/javagen"
	"noone/internal/secrets"
	"noone/internal/store"
)

type countingSecretStore struct {
	*secrets.FileStore
	mu       sync.Mutex
	puts     int
	queryGet int
}

func (s *countingSecretStore) Put(ref string, psk []byte) error {
	s.mu.Lock()
	s.puts++
	s.mu.Unlock()
	return s.FileStore.Put(ref, psk)
}

func (s *countingSecretStore) GetSecret(ref string) (string, error) {
	if strings.HasPrefix(ref, "noone:site-query:") {
		s.mu.Lock()
		s.queryGet++
		s.mu.Unlock()
	}
	return s.FileStore.GetSecret(ref)
}

func (s *countingSecretStore) queryReads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queryGet
}

func newSecretTestService(t *testing.T) (*Service, *countingSecretStore) {
	t.Helper()
	ws := t.TempDir()
	fs, err := secrets.NewFileStore(ws + "/keyring")
	if err != nil {
		t.Fatal(err)
	}
	cs := &countingSecretStore{FileStore: fs}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: cs, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc, cs
}

func TestRotateJavaFailurePreservesCredential(t *testing.T) {
	svc, sec := newSecretTestService(t)
	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "java", Runtime: "java"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatal(err)
	}
	beforePuts := sec.puts
	svc.mu.Lock()
	svc.secretCache[site.ID] = cachedSiteSecrets{credRef: site.CredentialRef}
	svc.mu.Unlock()
	if err := svc.store.SetSiteCredentialBound(ctx, site.ID, false); err != nil {
		t.Fatal(err)
	}
	_, err = svc.RotateSiteKeyWithOptions(ctx, site.ID, "", &javagen.JavaOptions{Container: "invalid"})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid input, got %v", err)
	}
	after, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || sec.puts != beforePuts {
		t.Fatal("failed generation replaced the site credential")
	}
	unchangedSite, err := svc.store.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchangedSite.CredentialBound {
		t.Fatal("failed generation changed credential binding")
	}
	svc.mu.Lock()
	_, cachePreserved := svc.secretCache[site.ID]
	svc.mu.Unlock()
	if !cachePreserved {
		t.Fatal("failed generation invalidated the existing credential cache")
	}
}

func TestCheckConnectionRefreshesHandshakeAndDetectsOfflineEndpoint(t *testing.T) {
	svc, _ := newSecretTestService(t)
	psk := bytes.Repeat([]byte{0x29}, 32)
	var requests atomic.Int32
	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, request map[string]any) map[string]any {
		return map[string]any{"status": "ok"}
	})
	serverConfig := ts.Config
	originalHandler := serverConfig.Handler
	serverConfig.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		originalHandler.ServeHTTP(w, r)
	})

	site, err := svc.CreateSite(context.Background(), CreateSiteInput{
		Name: "fresh-handshake", Runtime: "nodejs", Endpoint: ts.URL, PSKHex: hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err != nil {
		t.Fatalf("initial connection: %v", err)
	}
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err != nil {
		t.Fatalf("repeated connection: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("connection checks sent %d handshake requests, want 2", got)
	}
	ts.Close()
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err == nil {
		t.Fatal("cached capabilities hid the offline endpoint")
	}
}

func TestEmptyQueryParametersDoNotReadSecretStore(t *testing.T) {
	svc, sec := newSecretTestService(t)
	// Ping returns successfully only after a valid NNEP frame, but transport setup
	// and query-secret caching happen before that response is decoded.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "plain", Runtime: "php", Endpoint: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.CheckConnection(ctx, AdminActor(), site.ID); err == nil {
			t.Fatal("test server unexpectedly produced a valid NNEP response")
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.GetSiteCustomQueryParams(ctx, site.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := sec.queryReads(); got != 0 {
		t.Fatalf("empty query parameters caused %d SecretStore reads", got)
	}

	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{CustomQueryParams: &map[string]string{"gate": "one"}}); err != nil {
		t.Fatal(err)
	}
	q, err := svc.GetSiteCustomQueryParams(ctx, site.ID)
	if err != nil || q["gate"] != "one" {
		t.Fatalf("saved query params missing: %v %v", q, err)
	}
	if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{CustomQueryParams: &map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	reads := sec.queryReads()
	q, err = svc.GetSiteCustomQueryParams(ctx, site.ID)
	if err != nil || len(q) != 0 || sec.queryReads() != reads {
		t.Fatalf("removed query params still accessed SecretStore: %v %v", q, err)
	}
}

func TestQueryParameterReadFailureRetriesWithoutDroppingGate(t *testing.T) {
	svc, sec := newSecretTestService(t)
	ctx := context.Background()
	var requestQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestQuery = r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name: "query-retry", Runtime: "php", Endpoint: ts.URL,
		CustomQueryParams: map[string]string{"gate": "required"},
	})
	if err != nil {
		t.Fatal(err)
	}
	queryPath := sec.PathFor("noone:site-query:" + site.ID)
	if err := os.Rename(queryPath, queryPath+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(queryPath, 0o700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, err := svc.CheckConnection(ctx, AdminActor(), site.ID)
		if err == nil || !strings.Contains(err.Error(), "load site custom query parameters") {
			t.Fatalf("query read failure was not returned: %v", err)
		}
		if requestQuery != "" {
			t.Fatalf("request bypassed configured query gate: %q", requestQuery)
		}
	}
	if _, err := svc.GetSiteCustomQueryParams(ctx, site.ID); err == nil {
		t.Fatal("site editor hid query parameter read failure")
	}
	if err := os.Remove(queryPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(queryPath+".saved", queryPath); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckConnection(ctx, AdminActor(), site.ID); err == nil {
		t.Fatal("test server unexpectedly produced a valid NNEP response")
	}
	if requestQuery != "gate=required" {
		t.Fatalf("recovered request query=%q, want gate=required", requestQuery)
	}
	if _, err := svc.CheckConnection(ctx, AdminActor(), site.ID); err == nil {
		t.Fatal("test server unexpectedly produced a valid NNEP response")
	}
	reads := sec.queryReads()
	if _, err := svc.CheckConnection(ctx, AdminActor(), site.ID); err == nil {
		t.Fatal("test server unexpectedly produced a valid NNEP response")
	}
	if sec.queryReads() != reads {
		t.Fatal("successfully loaded query parameters bypassed the cache")
	}
}

func TestLegacyQueryParamRecoveryRetriesAfterReadFailure(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(ws, "noone.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSite(ctx, store.Site{
		ID: "legacy", Name: "Legacy", Runtime: "php",
		CredentialRef: "legacy-key", CredentialBound: true, CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(ws, "noone.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE sites DROP COLUMN custom_query_param_names`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	queryPath := sec.PathFor("noone:site-query:legacy")
	if err := os.Mkdir(queryPath, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = Open(Options{WorkspaceDir: ws, SecretStore: sec, SkipLock: true})
	if err == nil || !strings.Contains(err.Error(), "site legacy:") {
		t.Fatalf("legacy query read failure was not returned: %v", err)
	}
	st, err = store.Open(filepath.Join(ws, "noone.db"))
	if err != nil {
		t.Fatal(err)
	}
	version, err := st.UserVersion()
	if err != nil || version != store.SchemaVersion-1 {
		t.Fatalf("failed recovery advanced schema: version=%d err=%v", version, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(queryPath); err != nil {
		t.Fatal(err)
	}
	if err := sec.PutSecret("noone:site-query:legacy", `{"z":"last","a":"first"}`); err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	params, err := svc.GetSiteCustomQueryParams(ctx, "legacy")
	if err != nil || params["a"] != "first" || params["z"] != "last" {
		t.Fatalf("recovered query params=%v err=%v", params, err)
	}
	version, err = svc.store.UserVersion()
	if err != nil || version != store.SchemaVersion {
		t.Fatalf("successful recovery did not advance schema: version=%d err=%v", version, err)
	}
	if ids, err := svc.store.SitesMissingQueryParamMetadata(); err != nil || len(ids) != 0 {
		t.Fatalf("recovered sites still pending: %v %v", ids, err)
	}
	if err := svc.store.RecoverQueryParamMetadata(ctx, "legacy", []string{"changed"}); err != nil {
		t.Fatal(err)
	}
	site, err := svc.store.GetSite(ctx, "legacy")
	if err != nil || fmt.Sprint(site.CustomQueryParamNames) != "[a z]" {
		t.Fatalf("recovered metadata was overwritten: %v %v", site.CustomQueryParamNames, err)
	}
}

func TestQueryParamNamesArePersisted(t *testing.T) {
	svc, _ := newSecretTestService(t)
	ctx := context.Background()
	params := map[string]string{"z": "1", "a": "2"}
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "query", Runtime: "php", CustomQueryParams: params})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := svc.store.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.CustomQueryParamNames) != 2 || stored.CustomQueryParamNames[0] != "a" || stored.CustomQueryParamNames[1] != "z" {
		t.Fatalf("unexpected query names: %v", stored.CustomQueryParamNames)
	}
	if err := svc.store.UpdateSiteConfig(ctx, *stored); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimesMatch(t *testing.T) {
	cases := []struct {
		expected string
		reported string
		want     bool
	}{
		{"java", "java 1.8.0_342", true},
		{"java", "java 17.0.10", true},
		{"php", "php 8.3.6", true},
		{"nodejs", "node v22.1.0", true},
		{"dotnet", "dotnet 8.0.0", true},
		{"asp", "JScript 5.8", true},
		{"asp", "Classic-ASP-JScript", true},
		{"java", "1.8.0_342", true},
		{"java", "21.0.2", true},
		{"php", "8.3.6", true},
		{"php", "7.4.33-1ubuntu1", true},
		{"nodejs", "1.8.0_342", false},
		{"dotnet", "8.3.6", false},
		{"asp", "1.8.0_342", false},
		{"java", "php 8.3.6", false},
		{"php", "java 1.8.0_342", false},
		{"nodejs", "php 8.3.6", false},
	}
	for _, tc := range cases {
		if got := runtimesMatch(tc.expected, tc.reported); got != tc.want {
			t.Errorf("runtimesMatch(%q, %q) = %v, want %v", tc.expected, tc.reported, got, tc.want)
		}
	}
}
