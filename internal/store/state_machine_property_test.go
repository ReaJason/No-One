package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const storeModelMaxHopDepth = 4

type storeRelationalSnapshot struct {
	Groups              []SiteGroup
	Sites               []Site
	TrafficProfiles     []TrafficProfileRecord
	DatabaseConnections map[string][]DatabaseConnectionRecord
	MCP                 *MCPConfig
	Activities          []ActivityEntry
}

func captureStoreRelationalSnapshot(t *testing.T, s *Store) storeRelationalSnapshot {
	t.Helper()
	ctx := context.Background()
	groups, err := s.ListSiteGroups(ctx)
	if err != nil {
		t.Fatalf("ListSiteGroups: %v", err)
	}
	sites, err := s.ListSites(ctx, true)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	profiles, err := s.ListTrafficProfiles(ctx)
	if err != nil {
		t.Fatalf("ListTrafficProfiles: %v", err)
	}
	dbConns := make(map[string][]DatabaseConnectionRecord, len(sites))
	for _, site := range sites {
		conns, err := s.ListDatabaseConnections(ctx, site.ID)
		if err != nil {
			t.Fatalf("ListDatabaseConnections(%s): %v", site.ID, err)
		}
		dbConns[site.ID] = conns
	}
	mcpCfg, err := s.GetMCPConfig(ctx)
	if err != nil {
		t.Fatalf("GetMCPConfig: %v", err)
	}
	activities, _, err := s.ListActivityExport(ctx, ActivityFilter{}, 10000)
	if err != nil {
		t.Fatalf("ListActivityExport: %v", err)
	}
	return storeRelationalSnapshot{
		Groups:              groups,
		Sites:               sites,
		TrafficProfiles:     profiles,
		DatabaseConnections: dbConns,
		MCP:                 mcpCfg,
		Activities:          activities,
	}
}

func assertForeignKeyCheckEmpty(t *testing.T, s *Store) {
	t.Helper()
	if err := s.checkForeignKeys(); err != nil {
		t.Fatalf("PRAGMA foreign_key_check failed: %v", err)
	}
}

func computeProxyHopDepth(sitesByID map[string]Site, startID string, maxDepth int) (int, error) {
	seen := map[string]bool{startID: true}
	depth := 0
	cur := sitesByID[startID].ProxySiteID
	for cur != "" {
		if seen[cur] {
			return 0, fmt.Errorf("cycle detected in proxy_site_id chain starting at %s (revisited %s)", startID, cur)
		}
		target, exists := sitesByID[cur]
		if !exists {
			return 0, fmt.Errorf("dangling proxy_site_id %s from %s", cur, startID)
		}
		seen[cur] = true
		depth++
		if depth > maxDepth {
			return depth, fmt.Errorf("proxy_site_id chain from %s exceeds max hop depth %d (depth=%d)", startID, maxDepth, depth)
		}
		cur = target.ProxySiteID
	}
	return depth, nil
}

func assertProxyGraphAcyclicAndBounded(t *testing.T, sites []Site, maxDepth int) {
	t.Helper()
	byID := make(map[string]Site, len(sites))
	for _, st := range sites {
		byID[st.ID] = st
		if st.ProxyURL != "" && st.ProxySiteID != "" {
			t.Fatalf("site %s has both proxy_url=%q and proxy_site_id=%q", st.ID, st.ProxyURL, st.ProxySiteID)
		}
	}
	for _, st := range sites {
		if _, err := computeProxyHopDepth(byID, st.ID, maxDepth); err != nil {
			t.Fatalf("proxy hop graph invariant violated: %v", err)
		}
	}
}

func canAssignGroupParent(groups map[string]SiteGroup, selfID string, parentID *string) bool {
	if selfID == DefaultGroupID {
		return false
	}
	if parentID == nil {
		return true
	}
	pid := *parentID
	if pid == selfID || pid == DefaultGroupID {
		return false
	}
	seen := map[string]bool{selfID: true}
	ancestorDepth := 0
	cur := pid
	for cur != "" {
		if seen[cur] {
			return false
		}
		g, ok := groups[cur]
		if !ok || g.IsDefault {
			return false
		}
		seen[cur] = true
		ancestorDepth++
		if g.ParentID == nil {
			break
		}
		cur = *g.ParentID
	}
	var subtreeHeight func(id string) int
	subtreeHeight = func(id string) int {
		maxChild := 0
		for _, g := range groups {
			if g.ParentID != nil && *g.ParentID == id {
				if h := subtreeHeight(g.ID); h > maxChild {
					maxChild = h
				}
			}
		}
		return 1 + maxChild
	}
	height := 1
	if selfID != "" {
		height = subtreeHeight(selfID)
	}
	return ancestorDepth+height <= 5
}

func randomHexFromRNG(rng *rand.Rand, nBytes int) string {
	buf := make([]byte, nBytes)
	for i := range buf {
		buf[i] = byte(rng.UintN(256))
	}
	return hex.EncodeToString(buf)
}

func makeSpecialCanary(rng *rand.Rand, tag string, seq int) string {
	tokens := []string{
		"p@ss:w'rd\"$1%25\t密钥-[REDACTED]-••••",
		"k:9'8\"7$6@5%4\t明文-<SITE_PSK_REDACTED>-••••",
		"u:s'e\"r$p@w%d\t日本語-한국어-[REDACTED]-••••",
	}
	return fmt.Sprintf("%s#%d#%s#%s", tag, seq, tokens[rng.IntN(len(tokens))], randomHexFromRNG(rng, 6))
}

type expectedCanaryRecord struct {
	sitePSKs       map[string]string
	siteProxies    map[string]string
	siteHeaders    map[string]map[string]string
	siteQueries    map[string]map[string]string
	dbPasswords    map[string]string // siteID + ":" + connID -> raw password
	profilePass    map[string]string
	activityTokens map[string]string
	mcpToken       string
}

func newExpectedCanaryRecord() *expectedCanaryRecord {
	return &expectedCanaryRecord{
		sitePSKs:       make(map[string]string),
		siteProxies:    make(map[string]string),
		siteHeaders:    make(map[string]map[string]string),
		siteQueries:    make(map[string]map[string]string),
		dbPasswords:    make(map[string]string),
		profilePass:    make(map[string]string),
		activityTokens: make(map[string]string),
	}
}

func assertAllCanariesVerbatim(t *testing.T, snap storeRelationalSnapshot, exp *expectedCanaryRecord) {
	t.Helper()
	sitesByID := make(map[string]Site, len(snap.Sites))
	for _, st := range snap.Sites {
		sitesByID[st.ID] = st
	}
	for siteID, wantPSK := range exp.sitePSKs {
		st, ok := sitesByID[siteID]
		if !ok || st.PSKHex != wantPSK {
			t.Fatalf("site %s PSKHex = %q (exists=%v), want verbatim %q", siteID, st.PSKHex, ok, wantPSK)
		}
	}
	for siteID, wantProxy := range exp.siteProxies {
		st := sitesByID[siteID]
		if st.ProxyURL != wantProxy {
			t.Fatalf("site %s ProxyURL = %q, want verbatim %q", siteID, st.ProxyURL, wantProxy)
		}
	}
	for siteID, wantHdrs := range exp.siteHeaders {
		st := sitesByID[siteID]
		if !maps.Equal(st.CustomHeaders, wantHdrs) {
			t.Fatalf("site %s CustomHeaders = %#v, want verbatim %#v", siteID, st.CustomHeaders, wantHdrs)
		}
	}
	for siteID, wantQ := range exp.siteQueries {
		st := sitesByID[siteID]
		if !maps.Equal(st.CustomQueryParams, wantQ) {
			t.Fatalf("site %s CustomQueryParams = %#v, want verbatim %#v", siteID, st.CustomQueryParams, wantQ)
		}
	}
	for key, wantPass := range exp.dbPasswords {
		siteID, connID, _ := strings.Cut(key, ":")
		conns := snap.DatabaseConnections[siteID]
		found := false
		for _, c := range conns {
			if c.ID == connID {
				found = true
				var cfg map[string]string
				if err := json.Unmarshal([]byte(c.ConfigJSON), &cfg); err != nil {
					t.Fatalf("decode db config_json for %s: %v", key, err)
				}
				if cfg["password"] != wantPass {
					t.Fatalf("db connection %s password = %q, want verbatim %q", key, cfg["password"], wantPass)
				}
			}
		}
		if !found {
			t.Fatalf("missing db connection %s", key)
		}
	}
	profByID := make(map[string]TrafficProfileRecord, len(snap.TrafficProfiles))
	for _, p := range snap.TrafficProfiles {
		profByID[p.ID] = p
	}
	for profID, wantPass := range exp.profilePass {
		p, ok := profByID[profID]
		if !ok || p.Password != wantPass {
			t.Fatalf("traffic_profile %s password = %q (exists=%v), want verbatim %q", profID, p.Password, ok, wantPass)
		}
	}
	actByID := make(map[string]ActivityEntry, len(snap.Activities))
	for _, a := range snap.Activities {
		actByID[a.ID] = a
	}
	for actID, wantTok := range exp.activityTokens {
		a, ok := actByID[actID]
		if !ok || a.Details == nil || a.Details.Params["canary"] != wantTok || a.TargetPath != wantTok {
			t.Fatalf("activity %s canary mismatch: got=%+v want=%q", actID, a, wantTok)
		}
	}
	if exp.mcpToken != "" && (snap.MCP == nil || snap.MCP.Token != exp.mcpToken) {
		t.Fatalf("MCP token = %+v, want verbatim %q", snap.MCP, exp.mcpToken)
	}
}

func runStoreStatefulSeed(t *testing.T, seed uint64, steps int) (string, *Store, *expectedCanaryRecord) {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(seed, seed^0x517cc1b727220a95))
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "stateful.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	canaries := newExpectedCanaryRecord()
	mcpCanary := makeSpecialCanary(rng, "noone_mcp", 0)
	if err := s.UpsertMCPConfig(ctx, MCPConfig{
		Configured: true,
		Token:      mcpCanary,
		TokenHash:  randomHexFromRNG(rng, 32),
		Status:     "active",
		CreatedAt:  "2026-06-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertMCPConfig: %v", err)
	}
	canaries.mcpToken = mcpCanary

	runtimes := []string{"java", "php", "dotnet", "nodejs"}
	var groupIDs []string
	var siteIDs []string
	var profileIDs []string
	midReopens := 0
	midVacuums := 0

	for step := range steps {
		ts := fmt.Sprintf("2026-06-01T00:%02d:%02dZ", (step/60)%60, step%60)
		op := rng.IntN(12)
		if len(siteIDs) < 3 && op > 2 {
			op = 2 // Bias early steps to populate sites & groups
		}
		if op == 10 && midReopens >= 2 {
			op = 9
		}
		if op == 11 && midVacuums >= 2 {
			op = 6
		}

		switch op {
		case 0: // CreateGroup
			var parentID *string
			groups, err := s.ListSiteGroups(ctx)
			if err != nil {
				t.Fatalf("ListSiteGroups: %v", err)
			}
			byID := make(map[string]SiteGroup, len(groups))
			for _, g := range groups {
				byID[g.ID] = g
			}
			if len(groupIDs) > 0 && rng.IntN(2) == 0 {
				cand := groupIDs[rng.IntN(len(groupIDs))]
				if canAssignGroupParent(byID, "", &cand) {
					parentID = &cand
				}
			}
			gid := fmt.Sprintf("grp_%d_%d", seed, step)
			g := SiteGroup{
				ID:        gid,
				Name:      fmt.Sprintf("Group %d %s", step, "明文'\"$@"),
				ParentID:  parentID,
				SortOrder: rng.IntN(10),
				CreatedAt: ts,
			}
			if err := s.WithSiteGroupTx(ctx, func(tx *SiteGroupTx) error { return tx.Create(ctx, g) }); err != nil {
				t.Fatalf("CreateGroup: %v", err)
			}
			groupIDs = append(groupIDs, gid)

		case 1: // MoveGroup
			if len(groupIDs) == 0 {
				continue
			}
			groups, err := s.ListSiteGroups(ctx)
			if err != nil {
				t.Fatalf("ListSiteGroups: %v", err)
			}
			byID := make(map[string]SiteGroup, len(groups))
			for _, g := range groups {
				byID[g.ID] = g
			}
			targetID := groupIDs[rng.IntN(len(groupIDs))]
			target := byID[targetID]
			var nextParent *string
			if len(groupIDs) > 1 && rng.IntN(3) != 0 {
				cand := groupIDs[rng.IntN(len(groupIDs))]
				if canAssignGroupParent(byID, targetID, &cand) {
					nextParent = &cand
				}
			}
			target.ParentID = nextParent
			target.SortOrder = rng.IntN(20)
			if err := s.WithSiteGroupTx(ctx, func(tx *SiteGroupTx) error { return tx.Update(ctx, target) }); err != nil {
				t.Fatalf("MoveGroup: %v", err)
			}

		case 2: // CreateSite (+ special-char DB connection password canary)
			sid := fmt.Sprintf("site_%d_%d", seed, step)
			gid := DefaultGroupID
			if len(groupIDs) > 0 && rng.IntN(2) == 0 {
				gid = groupIDs[rng.IntN(len(groupIDs))]
			}
			tpid := "nnep-http-raw-v1"
			if len(profileIDs) > 0 && rng.IntN(2) == 0 {
				tpid = profileIDs[rng.IntN(len(profileIDs))]
			}
			pskHex := randomHexFromRNG(rng, 32)
			proxyRaw := fmt.Sprintf("socks5://user_%d:p@ss:w'rd\"$%d%%25@127.0.0.1:%d", step, step, 10000+step)
			hdrs := map[string]string{
				"Authorization": "Bearer " + makeSpecialCanary(rng, "hdr", step),
				"X-Literal-Tag": "[REDACTED] •••• 'quote' \"dbl\" $var @at %pct \t tab",
			}
			queries := map[string]string{
				"api_key": makeSpecialCanary(rng, "qry", step),
			}
			st := Site{
				ID:                    sid,
				GroupID:               gid,
				Name:                  fmt.Sprintf("Site-%d-明文", step),
				Runtime:               runtimes[rng.IntN(len(runtimes))],
				Endpoint:              fmt.Sprintf("http://127.0.0.1:%d/entry", 18000+step),
				ProxyURL:              proxyRaw,
				ProxyHasAuth:          true,
				TLSVerify:             rng.IntN(2) == 0,
				CACertPEM:             "-----BEGIN CERTIFICATE-----\n" + makeSpecialCanary(rng, "ca", step) + "\n-----END CERTIFICATE-----",
				CustomHeaders:         hdrs,
				CustomHeaderNames:     []string{"Authorization", "X-Literal-Tag"},
				CustomQueryParams:     queries,
				CustomQueryParamNames: []string{"api_key"},
				PSKHex:                pskHex,
				CredentialRef:         "noone:site:" + sid,
				CredentialBound:       true,
				TrafficProfileID:      tpid,
				CreatedAt:             ts,
			}
			if err := s.CreateSite(ctx, st); err != nil {
				t.Fatalf("CreateSite(%s): %v", sid, err)
			}
			siteIDs = append(siteIDs, sid)
			canaries.sitePSKs[sid] = pskHex
			canaries.siteProxies[sid] = proxyRaw
			canaries.siteHeaders[sid] = maps.Clone(hdrs)
			canaries.siteQueries[sid] = maps.Clone(queries)

			dbPass := makeSpecialCanary(rng, "dbpass", step)
			cfgRaw, _ := json.Marshal(map[string]string{
				"host":     "127.0.0.1",
				"user":     "db_admin",
				"password": dbPass,
			})
			connID := fmt.Sprintf("dbc_%d_%d", seed, step)
			if _, err := s.CreateDatabaseConnection(ctx, DatabaseConnectionRecord{
				ID:         connID,
				SiteID:     sid,
				Name:       fmt.Sprintf("primary_%d", step),
				Engine:     "postgres",
				ConfigJSON: string(cfgRaw),
				CreatedAt:  ts,
				UpdatedAt:  ts,
			}); err != nil {
				t.Fatalf("CreateDatabaseConnection: %v", err)
			}
			canaries.dbPasswords[sid+":"+connID] = dbPass

		case 3: // UpdateSite
			sid := siteIDs[rng.IntN(len(siteIDs))]
			cur, err := s.GetSite(ctx, sid)
			if err != nil {
				t.Fatalf("GetSite(%s): %v", sid, err)
			}
			newHdrs := map[string]string{
				"X-Updated-Secret": makeSpecialCanary(rng, "updhdr", step),
			}
			newQ := map[string]string{
				"q_secret": makeSpecialCanary(rng, "updqry", step),
			}
			cur.CustomHeaders = newHdrs
			cur.CustomHeaderNames = []string{"X-Updated-Secret"}
			cur.CustomQueryParams = newQ
			cur.CustomQueryParamNames = []string{"q_secret"}
			if cur.ProxySiteID == "" {
				newProxy := fmt.Sprintf("socks5://rot_%d:p@ss:w'rd$%d@127.0.0.1:9050", step, step)
				cur.ProxyURL = newProxy
				cur.ProxyHasAuth = true
				canaries.siteProxies[sid] = newProxy
			}
			if len(groupIDs) > 0 && rng.IntN(2) == 0 {
				cur.GroupID = groupIDs[rng.IntN(len(groupIDs))]
			}
			if err := s.UpdateSiteConfig(ctx, *cur); err != nil {
				t.Fatalf("UpdateSiteConfig(%s): %v", sid, err)
			}
			canaries.siteHeaders[sid] = maps.Clone(newHdrs)
			canaries.siteQueries[sid] = maps.Clone(newQ)

		case 4: // SetProxySiteID (acyclic & hop-bounded + conflict checks)
			if len(siteIDs) < 2 {
				continue
			}
			allSites, err := s.ListSites(ctx, true)
			if err != nil {
				t.Fatalf("ListSites: %v", err)
			}
			byID := make(map[string]Site, len(allSites))
			for _, item := range allSites {
				byID[item.ID] = item
			}
			srcID := siteIDs[rng.IntN(len(siteIDs))]
			src := byID[srcID]

			// Verify store rejects setting both ProxyURL and ProxySiteID or self-loop.
			badSelf := src
			badSelf.ProxyURL = ""
			badSelf.ProxySiteID = srcID
			if err := s.UpdateSiteConfig(ctx, badSelf); !errors.Is(err, ErrProxyConflict) {
				t.Fatalf("expected self-proxy ErrProxyConflict, got %v", err)
			}
			badBoth := src
			badBoth.ProxyURL = "socks5://u:p@127.0.0.1:1080"
			badBoth.ProxySiteID = siteIDs[(rng.IntN(len(siteIDs)-1)+1)%len(siteIDs)]
			if badBoth.ProxySiteID != srcID {
				if err := s.UpdateSiteConfig(ctx, badBoth); !errors.Is(err, ErrProxyConflict) {
					t.Fatalf("expected dual-proxy ErrProxyConflict, got %v", err)
				}
			}

			// Candidate valid hop mutation (either clear hop or attach to acyclic bounded target).
			if rng.IntN(4) == 0 {
				src.ProxySiteID = ""
				proxyRaw := fmt.Sprintf("socks5://direct_%d:p@ss'w:rd@127.0.0.1:1080", step)
				src.ProxyURL = proxyRaw
				src.ProxyHasAuth = true
				if err := s.UpdateSiteConfig(ctx, src); err != nil {
					t.Fatalf("clear ProxySiteID: %v", err)
				}
				canaries.siteProxies[srcID] = proxyRaw
				continue
			}
			dstID := siteIDs[rng.IntN(len(siteIDs))]
			if dstID == srcID {
				continue
			}
			trial := maps.Clone(byID)
			cand := src
			cand.ProxyURL = ""
			cand.ProxyHasAuth = false
			cand.ProxySiteID = dstID
			trial[srcID] = cand

			validGraph := true
			for id := range trial {
				if _, err := computeProxyHopDepth(trial, id, storeModelMaxHopDepth); err != nil {
					validGraph = false
					break
				}
			}
			if !validGraph {
				continue
			}
			if err := s.UpdateSiteConfig(ctx, cand); err != nil {
				t.Fatalf("SetProxySiteID(%s -> %s): %v", srcID, dstID, err)
			}
			canaries.siteProxies[srcID] = ""

			// Also verify DeleteSite blocks deleting an active upstream proxy hop (ON DELETE RESTRICT / SiteInUseAsProxyError).
			var inUseErr *SiteInUseAsProxyError
			if delErr := s.DeleteSite(ctx, dstID); !errors.As(delErr, &inUseErr) {
				t.Fatalf("DeleteSite on referenced proxy hop %s returned %v, want *SiteInUseAsProxyError", dstID, delErr)
			}

		case 5: // CreateTrafficProfile
			pid := fmt.Sprintf("tp_%d_%d", seed, step)
			pw := makeSpecialCanary(rng, "tppass", step)
			pskHex := randomHexFromRNG(rng, 32)
			specRaw, _ := json.Marshal(map[string]any{
				"id":       pid,
				"name":     "Custom TP " + pid,
				"password": pw,
				"psk_hex":  pskHex,
			})
			rec := TrafficProfileRecord{
				ID:           pid,
				Name:         "Custom TP " + pid,
				Description:  "Canary description '$\"@%\t••••",
				Builtin:      false,
				Password:     pw,
				PSKHex:       pskHex,
				SpecJSON:     string(specRaw),
				ContractHash: randomHexFromRNG(rng, 32),
				CreatedAt:    ts,
				UpdatedAt:    ts,
			}
			if err := s.CreateTrafficProfile(ctx, rec); err != nil {
				t.Fatalf("CreateTrafficProfile: %v", err)
			}
			profileIDs = append(profileIDs, pid)
			canaries.profilePass[pid] = pw

		case 6: // RotateSiteKey
			sid := siteIDs[rng.IntN(len(siteIDs))]
			newPSK := randomHexFromRNG(rng, 32)
			if err := s.UpdateSitePSKHex(ctx, sid, newPSK); err != nil {
				t.Fatalf("UpdateSitePSKHex: %v", err)
			}
			canaries.sitePSKs[sid] = newPSK

		case 7: // ArchiveSite
			sid := siteIDs[rng.IntN(len(siteIDs))]
			archTS := ts
			if err := s.SetSiteArchivedAt(ctx, sid, &archTS); err != nil {
				t.Fatalf("ArchiveSite: %v", err)
			}

		case 8: // UnarchiveSite
			sid := siteIDs[rng.IntN(len(siteIDs))]
			if err := s.SetSiteArchivedAt(ctx, sid, nil); err != nil {
				t.Fatalf("UnarchiveSite: %v", err)
			}

		case 9: // RecordActivity
			sid := siteIDs[rng.IntN(len(siteIDs))]
			actID := fmt.Sprintf("act_%d_%d", seed, step)
			tok := makeSpecialCanary(rng, "act", step)
			actorType := "admin"
			if rng.IntN(2) == 0 {
				actorType = "mcp"
			}
			decision := "allow"
			if rng.IntN(3) == 0 {
				decision = "deny"
			}
			if err := s.AppendActivity(ctx, ActivityEntry{
				ID:           actID,
				CreatedAt:    ts,
				ActorType:    actorType,
				ClientID:     "platform",
				RequestID:    fmt.Sprintf("req_%d_%d", seed, step),
				Action:       "stateful.canary_op",
				TargetSiteID: sid,
				TargetPath:   tok,
				Decision:     decision,
				ResultCode:   "ok",
				Details: &ActivityDetails{
					Summary:    "Stateful activity " + tok,
					TargetPath: tok,
					Params:     map[string]any{"canary": tok},
				},
			}); err != nil {
				t.Fatalf("AppendActivity: %v", err)
			}
			canaries.activityTokens[actID] = tok

		case 10: // ReopenStore mid-sequence
			midReopens++
			before := captureStoreRelationalSnapshot(t, s)
			if err := s.Close(); err != nil {
				t.Fatalf("Close before reopen: %v", err)
			}
			s, err = Open(dbPath)
			if err != nil {
				t.Fatalf("Reopen Open(%s): %v", dbPath, err)
			}
			after := captureStoreRelationalSnapshot(t, s)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("relational state drifted across ReopenStore at step %d", step)
			}

		case 11: // ExportDatabase via VACUUM INTO mid-sequence
			midVacuums++
			exportPath := filepath.Join(dir, fmt.Sprintf("export_%d.db", step))
			if err := s.VacuumInto(ctx, exportPath); err != nil {
				t.Fatalf("VacuumInto(%s): %v", exportPath, err)
			}
			expStore, err := Open(exportPath)
			if err != nil {
				t.Fatalf("Open(exported): %v", err)
			}
			assertForeignKeyCheckEmpty(t, expStore)
			liveSnap := captureStoreRelationalSnapshot(t, s)
			expSnap := captureStoreRelationalSnapshot(t, expStore)
			_ = expStore.Close()
			_ = os.Remove(exportPath)
			if !reflect.DeepEqual(liveSnap, expSnap) {
				t.Fatalf("exported database relational state differed from live store at step %d", step)
			}
		}

		assertForeignKeyCheckEmpty(t, s)
		curSites, err := s.ListSites(ctx, true)
		if err != nil {
			t.Fatalf("ListSites check: %v", err)
		}
		assertProxyGraphAcyclicAndBounded(t, curSites, storeModelMaxHopDepth)
	}

	return dbPath, s, canaries
}

func TestStoreStatefulPropertyModel(t *testing.T) {
	seeds := []uint64{101, 202, 303, 404, 505}
	steps := 55
	if testing.Short() {
		steps = 36
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			dbPath, s, canaries := runStoreStatefulSeed(t, seed, steps)
			defer func() {
				if s != nil {
					_ = s.Close()
				}
			}()

			liveSnap := captureStoreRelationalSnapshot(t, s)
			assertForeignKeyCheckEmpty(t, s)
			assertProxyGraphAcyclicAndBounded(t, liveSnap.Sites, storeModelMaxHopDepth)
			assertAllCanariesVerbatim(t, liveSnap, canaries)

			// Export via VACUUM INTO before closing, then reopen both live and exported stores and compare.
			exportPath := filepath.Join(filepath.Dir(dbPath), "final-export.db")
			if err := s.VacuumInto(context.Background(), exportPath); err != nil {
				t.Fatalf("final VacuumInto: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			s = nil

			reopened, err := Open(dbPath)
			if err != nil {
				t.Fatalf("final Reopen: %v", err)
			}
			defer func() { _ = reopened.Close() }()

			exported, err := Open(exportPath)
			if err != nil {
				t.Fatalf("Open final export: %v", err)
			}
			defer func() { _ = exported.Close() }()

			assertForeignKeyCheckEmpty(t, reopened)
			assertForeignKeyCheckEmpty(t, exported)

			reopenedSnap := captureStoreRelationalSnapshot(t, reopened)
			exportedSnap := captureStoreRelationalSnapshot(t, exported)
			if !reflect.DeepEqual(liveSnap, reopenedSnap) {
				t.Fatal("reopened store relational state diverged from live store")
			}
			if !reflect.DeepEqual(reopenedSnap, exportedSnap) {
				t.Fatal("VACUUM INTO exported store relational state diverged from reopened store")
			}
			assertAllCanariesVerbatim(t, exportedSnap, canaries)
		})
	}
}

func TestStoreSchemaMigrationUpgradePreservesStatefulGraphAndCanaries(t *testing.T) {
	dbPath, s, canaries := runStoreStatefulSeed(t, 2027, 40)
	beforeUpgrade := captureStoreRelationalSnapshot(t, s)

	// Simulate an older schema version (v8) on a rich relational dataset and reopen to run backup + full migration.
	if _, err := s.db.Exec(`PRAGMA user_version = 8`); err != nil {
		_ = s.Close()
		t.Fatalf("set user_version=8: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close pre-migration: %v", err)
	}

	upgraded, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(upgrade v8->%d): %v", SchemaVersion, err)
	}
	defer func() { _ = upgraded.Close() }()

	ver, err := upgraded.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("upgraded UserVersion = %d err=%v, want %d", ver, err, SchemaVersion)
	}
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 verified migration backup, got %v err=%v", backups, err)
	}
	assertForeignKeyCheckEmpty(t, upgraded)

	afterUpgrade := captureStoreRelationalSnapshot(t, upgraded)
	assertProxyGraphAcyclicAndBounded(t, afterUpgrade.Sites, storeModelMaxHopDepth)
	assertAllCanariesVerbatim(t, afterUpgrade, canaries)

	// Site IDs, group IDs, and activity counts must all survive schema migration without loss.
	var beforeSiteIDs, afterSiteIDs []string
	for _, st := range beforeUpgrade.Sites {
		beforeSiteIDs = append(beforeSiteIDs, st.ID)
	}
	for _, st := range afterUpgrade.Sites {
		afterSiteIDs = append(afterSiteIDs, st.ID)
	}
	if !slices.Equal(beforeSiteIDs, afterSiteIDs) || len(beforeUpgrade.Activities) != len(afterUpgrade.Activities) {
		t.Fatalf("migration lost entities: sites %d->%d activities %d->%d",
			len(beforeSiteIDs), len(afterSiteIDs), len(beforeUpgrade.Activities), len(afterUpgrade.Activities))
	}
}
