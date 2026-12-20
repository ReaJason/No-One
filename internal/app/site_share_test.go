package app_test

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func openShareTestWorkspace(t *testing.T) *app.Service {
	t.Helper()
	svc, err := app.Open(app.Options{
		WorkspaceDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestSiteShareLinkAcrossWorkspacesHandshakeAndProfileIsolation(t *testing.T) {
	ctx := context.Background()
	wsA := openShareTestWorkspace(t)
	wsB := openShareTestWorkspace(t)

	// Workspace A and Workspace B automatically have distinct random builtin profile passwords.
	profA, err := wsA.GetTrafficProfile(ctx, "nnep-http-raw-v1")
	if err != nil {
		t.Fatalf("wsA GetTrafficProfile: %v", err)
	}
	profB, err := wsB.GetTrafficProfile(ctx, "nnep-http-raw-v1")
	if err != nil {
		t.Fatalf("wsB GetTrafficProfile: %v", err)
	}
	if strings.EqualFold(profA.PSKHex, profB.PSKHex) {
		t.Fatalf("expected independent workspace builtin PSKs, both were %q", profA.PSKHex)
	}

	pskBytesA, err := hex.DecodeString(profA.PSKHex)
	if err != nil {
		t.Fatalf("decode profA PSKHex: %v", err)
	}
	liveServer, _ := sessiontest.NewServer(t, pskBytesA, func(_ context.Context, req map[string]any) map[string]any {
		return map[string]any{"status": "ok", "echo": req["api"]}
	})

	parentGrp, err := wsA.CreateSiteGroup(ctx, app.CreateSiteGroupInput{Name: "RedTeam"})
	if err != nil {
		t.Fatalf("CreateSiteGroup parent: %v", err)
	}
	childGrp, err := wsA.CreateSiteGroup(ctx, app.CreateSiteGroupInput{Name: "EastCluster", ParentID: &parentGrp.ID})
	if err != nil {
		t.Fatalf("CreateSiteGroup child: %v", err)
	}

	siteA, err := wsA.CreateSite(ctx, app.CreateSiteInput{
		GroupID:           childGrp.ID,
		Name:              "Prod-Node-Gateway",
		Runtime:           "nodejs",
		Endpoint:          liveServer.URL,
		ProxyURL:          "http://proxyuser:proxypass@127.0.0.1:18080",
		TLSFingerprint:    "chrome_120",
		CustomHeaders:     map[string]string{"X-Team-Gate": "alpha-secret"},
		CustomQueryParams: map[string]string{"env": "prod"},
		TrafficProfileID:  "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("wsA CreateSite: %v", err)
	}

	// Verify stripping proxy when IncludeProxy=false vs keeping full plaintext proxy when IncludeProxy=true.
	noProxyItems, err := wsA.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{
		SiteIDs:      []string{siteA.ID},
		IncludeProxy: false,
	})
	if err != nil {
		t.Fatalf("BuildSiteShareLinks(IncludeProxy=false): %v", err)
	}
	if len(noProxyItems) != 1 || noProxyItems[0].HasProxy {
		t.Fatalf("expected stripped proxy in link item, got %+v", noProxyItems)
	}

	withProxyItems, err := wsA.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{
		SiteIDs:      []string{siteA.ID},
		IncludeProxy: true,
	})
	if err != nil {
		t.Fatalf("BuildSiteShareLinks(IncludeProxy=true): %v", err)
	}
	if len(withProxyItems) != 1 || !withProxyItems[0].HasProxy || !withProxyItems[0].IsLoopbackProxy {
		t.Fatalf("expected loopback proxy metadata on share item, got %+v", withProxyItems)
	}
	shareLink := withProxyItems[0].ShareLink

	// Parse inside Workspace B from surrounding chat text.
	chatMessage := "Please take over this node:\n" + shareLink + "\nThanks!"
	parsed, err := wsB.ParseSiteShareLinks(ctx, chatMessage, nil)
	if err != nil {
		t.Fatalf("wsB ParseSiteShareLinks: %v", err)
	}
	if len(parsed) != 1 || !parsed[0].Valid {
		t.Fatalf("expected 1 valid parsed link, got %+v", parsed)
	}
	if !parsed[0].IsLoopbackProxy {
		t.Errorf("expected IsLoopbackProxy=true for 127.0.0.1 proxy")
	}
	if parsed[0].Payload.ProxyURL != "http://proxyuser:proxypass@127.0.0.1:18080" {
		t.Errorf("proxy_url = %q, want verbatim plaintext credentials", parsed[0].Payload.ProxyURL)
	}
	if parsed[0].MatchedLocalProfileID != "" {
		t.Errorf("expected no local profile match when PSKs differ, got %q", parsed[0].MatchedLocalProfileID)
	}

	// Import into Workspace B clearing the sender's unreachable loopback proxy and preserving group hierarchy.
	imported, err := wsB.ImportSiteShareLinks(ctx, app.ImportSiteShareInput{
		RawText:           chatMessage,
		GroupID:           store.DefaultGroupID,
		PreserveGroupPath: true,
		ConflictPolicy:    app.ShareConflictUpdateExisting,
		ProxyMode:         app.ShareProxyClear,
	})
	if err != nil {
		t.Fatalf("wsB ImportSiteShareLinks: %v", err)
	}
	if len(imported.Created) != 1 {
		t.Fatalf("len(Created) = %d, want 1", len(imported.Created))
	}
	siteB := imported.Created[0]
	if siteB.ProxyURL != "" {
		t.Errorf("expected ProxyMode=clear to clear proxy_url, got %q", siteB.ProxyURL)
	}
	if siteB.PSKHex != siteA.PSKHex {
		t.Fatalf("imported PSKHex = %q, want %q", siteB.PSKHex, siteA.PSKHex)
	}
	if siteB.TrafficProfileID != siteB.ID+"-traffic" {
		t.Errorf("TrafficProfileID = %q, want detached %q", siteB.TrafficProfileID, siteB.ID+"-traffic")
	}
	if siteB.DeployedTrafficHash != siteB.TrafficProfileHash {
		t.Errorf("DeployedTrafficHash = %q, TrafficProfileHash = %q; want equal (no false drift)", siteB.DeployedTrafficHash, siteB.TrafficProfileHash)
	}
	if siteB.CustomHeaders["X-Team-Gate"] != "alpha-secret" || siteB.CustomQueryParams["env"] != "prod" {
		t.Errorf("custom headers/query not preserved: headers=%v query=%v", siteB.CustomHeaders, siteB.CustomQueryParams)
	}

	// Verify group hierarchy RedTeam -> EastCluster was created in Workspace B.
	groupsB, err := wsB.ListSiteGroups(ctx)
	if err != nil {
		t.Fatalf("wsB ListSiteGroups: %v", err)
	}
	var foundChild *store.SiteGroup
	for i := range groupsB {
		if groupsB[i].ID == siteB.GroupID {
			foundChild = &groupsB[i]
			break
		}
	}
	if foundChild == nil || foundChild.Name != "EastCluster" || foundChild.ParentID == nil {
		t.Fatalf("expected imported site in EastCluster child group, got %+v", foundChild)
	}

	// Workspace B must complete a real NNEP/2.0 handshake against liveServer!
	reportedRuntime, err := wsB.CheckConnection(ctx, app.AdminActor(), siteB.ID)
	if err != nil {
		t.Fatalf("wsB CheckConnection on imported site failed: %v", err)
	}
	if !strings.Contains(reportedRuntime, "nodejs") {
		t.Errorf("reportedRuntime = %q, want nodejs", reportedRuntime)
	}

	// Rotating Workspace B's own builtin nnep-http-raw-v1 password MUST NOT break siteB's connection!
	if _, err := wsB.UpdateTrafficProfilePassword(ctx, "nnep-http-raw-v1", "", true); err != nil {
		t.Fatalf("wsB UpdateTrafficProfilePassword: %v", err)
	}
	if _, err := wsB.CheckConnection(ctx, app.AdminActor(), siteB.ID); err != nil {
		t.Fatalf("wsB CheckConnection failed after rotating local builtin profile password: %v", err)
	}

	// Imported site in Workspace B must start with zero MCP plugin permissions.
	permsB, err := wsB.ListMCPSitePermissions(ctx)
	if err != nil {
		t.Fatalf("wsB ListMCPSitePermissions: %v", err)
	}
	if len(permsB) != 0 {
		t.Errorf("expected 0 auto-granted MCP permissions on imported site, got %+v", permsB)
	}
}

func TestSiteShareConflictPoliciesAndSharedProfileMatching(t *testing.T) {
	ctx := context.Background()
	wsA := openShareTestWorkspace(t)
	wsB := openShareTestWorkspace(t)

	// Create identical custom profile with explicit team password in both workspaces.
	teamProfile := traffic.DefaultTrafficProfile()
	teamProfile.ID = ""
	teamProfile.Hash = ""
	teamProfile.Name = "Team JSON Profile"
	teamProfile.Builtin = false
	teamProfile.Password = "team-shared-passphrase-2026"
	teamProfile.Request.Carrier = traffic.CarrierSpec{
		Type:     traffic.CarrierTemplate,
		Template: `{"frame":"{{payload}}"}`,
	}
	teamProfile.Request.ContentType = "application/json"
	teamProfile.Request.Encoding = traffic.EncodingBase64URL
	teamProfile.Response.Carrier = traffic.CarrierSpec{
		Type:     traffic.CarrierTemplate,
		Template: `{"ack":"{{payload}}"}`,
	}
	teamProfile.Response.ContentType = "application/json"
	teamProfile.Response.Encoding = traffic.EncodingBase64URL

	createdProfA, err := wsA.CreateTrafficProfile(ctx, teamProfile)
	if err != nil {
		t.Fatalf("wsA CreateTrafficProfile: %v", err)
	}
	createdProfB, err := wsB.CreateTrafficProfile(ctx, teamProfile)
	if err != nil {
		t.Fatalf("wsB CreateTrafficProfile: %v", err)
	}

	siteA, err := wsA.CreateSite(ctx, app.CreateSiteInput{
		Name:             "ERP-Backend",
		Runtime:          "java",
		Endpoint:         "https://erp.internal.example/api/entry",
		TrafficProfileID: createdProfA.ID,
	})
	if err != nil {
		t.Fatalf("wsA CreateSite: %v", err)
	}

	links1, err := wsA.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{
		SiteIDs:      []string{siteA.ID},
		IncludeProxy: true,
	})
	if err != nil {
		t.Fatalf("BuildSiteShareLinks #1: %v", err)
	}

	// First import into Workspace B: should bind directly to createdProfB.ID!
	imp1, err := wsB.ImportSiteShareLinks(ctx, app.ImportSiteShareInput{
		Links:            []string{links1[0].ShareLink},
		ConflictPolicy:   app.ShareConflictUpdateExisting,
		ProxyMode:        app.ShareProxyOverride,
		OverrideProxyURL: "socks5://10.0.0.2:1080",
		NameOverride:     "ERP-Backend-TeamB",
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks #1: %v", err)
	}
	siteB := imp1.Created[0]
	if siteB.Name != "ERP-Backend-TeamB" {
		t.Errorf("NameOverride got %q, want ERP-Backend-TeamB", siteB.Name)
	}
	if siteB.ProxyURL != "socks5://10.0.0.2:1080" {
		t.Errorf("OverrideProxyURL got %q, want socks5://10.0.0.2:1080", siteB.ProxyURL)
	}
	if siteB.TrafficProfileID != createdProfB.ID {
		t.Errorf("TrafficProfileID = %q, want matched local profile %q", siteB.TrafficProfileID, createdProfB.ID)
	}

	// Re-importing with skip_existing skips without creating duplicates.
	impSkip, err := wsB.ImportSiteShareLinks(ctx, app.ImportSiteShareInput{
		Links:          []string{links1[0].ShareLink},
		ConflictPolicy: app.ShareConflictSkipExisting,
		ProxyMode:      app.ShareProxyKeep,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks skip_existing: %v", err)
	}
	if len(impSkip.Skipped) != 1 || impSkip.Skipped[0].ID != siteB.ID {
		t.Fatalf("expected site %s skipped, got %+v", siteB.ID, impSkip)
	}

	// Referenced profile cannot have its password mutated in place; rotate by cloning a new profile and switching the site.
	if _, err := wsA.UpdateTrafficProfilePassword(ctx, createdProfA.ID, "team-rotated-pass-v2", false); !errors.Is(err, store.ErrTrafficProfileInUse) {
		t.Fatalf("wsA UpdateTrafficProfilePassword on referenced profile err = %v, want ErrTrafficProfileInUse", err)
	}
	rotatedProfileSpec := teamProfile
	rotatedProfileSpec.Name = "Team JSON Profile v2"
	rotatedProfileSpec.Password = "team-rotated-pass-v2"
	rotatedProfA, err := wsA.CreateTrafficProfile(ctx, rotatedProfileSpec)
	if err != nil {
		t.Fatalf("wsA CreateTrafficProfile rotated: %v", err)
	}
	newHeaders := map[string]string{"X-Rotated-Gate": "v2"}
	if _, err := wsA.UpdateSite(ctx, siteA.ID, app.UpdateSiteInput{
		CustomHeaders:    &newHeaders,
		TrafficProfileID: &rotatedProfA.ID,
	}); err != nil {
		t.Fatalf("wsA UpdateSite: %v", err)
	}
	links2, err := wsA.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{
		SiteIDs:      []string{siteA.ID},
		IncludeProxy: true,
	})
	if err != nil {
		t.Fatalf("BuildSiteShareLinks #2: %v", err)
	}

	// Import with update_existing preserves siteB.ID while updating PSKHex and CustomHeaders.
	impUpdate, err := wsB.ImportSiteShareLinks(ctx, app.ImportSiteShareInput{
		Links:          []string{links2[0].ShareLink},
		ConflictPolicy: app.ShareConflictUpdateExisting,
		ProxyMode:      app.ShareProxyKeep,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks update_existing: %v", err)
	}
	if len(impUpdate.Updated) != 1 || impUpdate.Updated[0].ID != siteB.ID {
		t.Fatalf("expected existing site %s updated in-place, got %+v", siteB.ID, impUpdate)
	}
	if impUpdate.Updated[0].CustomHeaders["X-Rotated-Gate"] != "v2" {
		t.Errorf("updated headers = %v, want X-Rotated-Gate=v2", impUpdate.Updated[0].CustomHeaders)
	}
	if impUpdate.Updated[0].PSKHex == siteB.PSKHex {
		t.Errorf("expected PSKHex to update after sender rotated password")
	}

	// Import with create creates a second distinct site record.
	impCreate, err := wsB.ImportSiteShareLinks(ctx, app.ImportSiteShareInput{
		Links:          []string{links2[0].ShareLink},
		ConflictPolicy: app.ShareConflictCreate,
		ProxyMode:      app.ShareProxyKeep,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks create: %v", err)
	}
	if len(impCreate.Created) != 1 || impCreate.Created[0].ID == siteB.ID {
		t.Fatalf("expected new distinct site record, got %+v", impCreate)
	}
}

func TestSiteSharePreconditionsAndErrorCases(t *testing.T) {
	ctx := context.Background()
	ws := openShareTestWorkspace(t)

	noEndpointSite, err := ws.CreateSite(ctx, app.CreateSiteInput{
		Name:    "DraftOnly",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite DraftOnly: %v", err)
	}
	if _, err := ws.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{
		SiteIDs:      []string{noEndpointSite.ID},
		IncludeProxy: true,
	}); !errors.Is(err, app.ErrInvalidInput) {
		t.Fatalf("sharing site without endpoint: err = %v, want ErrInvalidInput", err)
	}

	boundSite, err := ws.CreateSite(ctx, app.CreateSiteInput{
		Name:     "BoundPHP",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:18111/a.php",
	})
	if err != nil {
		t.Fatalf("CreateSite BoundPHP: %v", err)
	}
	newEP := "http://127.0.0.1:18111/b.php"
	if _, err := ws.UpdateSite(ctx, boundSite.ID, app.UpdateSiteInput{Endpoint: &newEP}); err != nil {
		t.Fatalf("UpdateSite endpoint: %v", err)
	}
	if _, err := ws.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{
		SiteIDs:      []string{boundSite.ID},
		IncludeProxy: true,
	}); !errors.Is(err, app.ErrCredentialUnbound) {
		t.Fatalf("sharing site with unbound credential: err = %v, want ErrCredentialUnbound", err)
	}

	parsedBad, err := ws.ParseSiteShareLinks(ctx, "check noone://site/v99/abcd and noone://site/v1/not_zlib", nil)
	if err != nil {
		t.Fatalf("ParseSiteShareLinks invalid tokens: %v", err)
	}
	if len(parsedBad) != 2 || parsedBad[0].ErrorCode != "unsupported_version" || parsedBad[1].ErrorCode != "corrupt_share_link" {
		t.Fatalf("unexpected parse error codes: %+v", parsedBad)
	}
}
