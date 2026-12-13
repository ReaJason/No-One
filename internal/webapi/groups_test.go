package webapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/store"
)

func doAuthedJSON(t *testing.T, h http.Handler, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, reader)
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSiteGroupsLifecycleAndHierarchy(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// 1. Fresh workspace automatically has Default group
	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/groups", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list groups = %d: %s", rec.Code, rec.Body.String())
	}
	var listRes struct {
		Groups []struct {
			ID        string  `json:"id"`
			Name      string  `json:"name"`
			ParentID  *string `json:"parent_id"`
			IsDefault bool    `json:"is_default"`
			SiteCount int     `json:"site_count"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode list groups: %v", err)
	}
	if len(listRes.Groups) != 1 || listRes.Groups[0].ID != store.DefaultGroupID || !listRes.Groups[0].IsDefault {
		t.Fatalf("expected seeded default group, got %+v", listRes.Groups)
	}

	// 2. Default group cannot be edited, deleted, or used as parent
	if r := doAuthedJSON(t, h, token, http.MethodPatch, "/api/groups/default", map[string]any{"name": "Renamed"}); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 editing default group, got %d (%s)", r.Code, r.Body.String())
	}
	if r := doAuthedJSON(t, h, token, http.MethodDelete, "/api/groups/default", nil); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting default group, got %d (%s)", r.Code, r.Body.String())
	}
	if r := doAuthedJSON(t, h, token, http.MethodPost, "/api/groups", map[string]any{"name": "UnderDefault", "parent_id": "default"}); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 creating subgroup under default, got %d (%s)", r.Code, r.Body.String())
	}

	// 3. Create root group "ERP Platform" and child group "Order Service"
	recERP := doAuthedJSON(t, h, token, http.MethodPost, "/api/groups", map[string]any{"name": "ERP Platform"})
	if recERP.Code != http.StatusCreated {
		t.Fatalf("create ERP group = %d: %s", recERP.Code, recERP.Body.String())
	}
	var erpResp struct {
		Group struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"group"`
	}
	_ = json.Unmarshal(recERP.Body.Bytes(), &erpResp)
	erpID := erpResp.Group.ID

	// Duplicate sibling name (case-insensitive) should conflict with 409
	if r := doAuthedJSON(t, h, token, http.MethodPost, "/api/groups", map[string]any{"name": "erp platform"}); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate sibling group, got %d (%s)", r.Code, r.Body.String())
	}

	recOrder := doAuthedJSON(t, h, token, http.MethodPost, "/api/groups", map[string]any{"name": "Order Service", "parent_id": erpID})
	if recOrder.Code != http.StatusCreated {
		t.Fatalf("create child group = %d: %s", recOrder.Code, recOrder.Body.String())
	}
	var orderResp struct {
		Group struct {
			ID       string  `json:"id"`
			ParentID *string `json:"parent_id"`
		} `json:"group"`
	}
	_ = json.Unmarshal(recOrder.Body.Bytes(), &orderResp)
	orderID := orderResp.Group.ID
	if orderResp.Group.ParentID == nil || *orderResp.Group.ParentID != erpID {
		t.Fatalf("expected parent_id=%s, got %+v", erpID, orderResp.Group.ParentID)
	}

	// 4. Cycle prevention: cannot move ERP under Order Service
	if r := doAuthedJSON(t, h, token, http.MethodPatch, "/api/groups/"+erpID, map[string]any{"parent_id": orderID}); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on cycle move, got %d (%s)", r.Code, r.Body.String())
	}

	// 5. Create site without group_id -> defaults to "default"; create site in Order Service -> belongs to orderID
	rSiteDef := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":    "Default Site",
		"runtime": "php",
	})
	if rSiteDef.Code != http.StatusCreated {
		t.Fatalf("create default site = %d: %s", rSiteDef.Code, rSiteDef.Body.String())
	}
	var sDef struct {
		Site struct {
			ID        string `json:"id"`
			GroupID   string `json:"group_id"`
			GroupName string `json:"group_name"`
		} `json:"site"`
	}
	_ = json.Unmarshal(rSiteDef.Body.Bytes(), &sDef)
	if sDef.Site.GroupID != store.DefaultGroupID || sDef.Site.GroupName != store.DefaultGroupName {
		t.Fatalf("expected default group assignment, got %+v", sDef.Site)
	}

	rSiteOrder := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":     "Order Node",
		"runtime":  "nodejs",
		"group_id": orderID,
	})
	if rSiteOrder.Code != http.StatusCreated {
		t.Fatalf("create grouped site = %d: %s", rSiteOrder.Code, rSiteOrder.Body.String())
	}
	var sOrder struct {
		Site struct {
			ID        string `json:"id"`
			GroupID   string `json:"group_id"`
			GroupName string `json:"group_name"`
		} `json:"site"`
	}
	_ = json.Unmarshal(rSiteOrder.Body.Bytes(), &sOrder)
	if sOrder.Site.GroupID != orderID || sOrder.Site.GroupName != "Order Service" {
		t.Fatalf("expected Order Service group, got %+v", sOrder.Site)
	}

	// 6. Move Default Site into ERP Platform via PATCH /api/sites/{id}
	rMove := doAuthedJSON(t, h, token, http.MethodPatch, "/api/sites/"+sDef.Site.ID, map[string]any{
		"group_id": erpID,
	})
	if rMove.Code != http.StatusOK {
		t.Fatalf("move site = %d: %s", rMove.Code, rMove.Body.String())
	}

	// 7. Rename Order Service and move it to root (parent_id: null) then back under ERP
	rRename := doAuthedJSON(t, h, token, http.MethodPatch, "/api/groups/"+orderID, map[string]any{
		"name":      "Orders API",
		"parent_id": nil,
	})
	if rRename.Code != http.StatusOK {
		t.Fatalf("rename/reparent group = %d: %s", rRename.Code, rRename.Body.String())
	}
	var renamed struct {
		Group struct {
			Name     string  `json:"name"`
			ParentID *string `json:"parent_id"`
		} `json:"group"`
	}
	_ = json.Unmarshal(rRename.Body.Bytes(), &renamed)
	if renamed.Group.Name != "Orders API" || renamed.Group.ParentID != nil {
		t.Fatalf("unexpected updated group: %+v", renamed.Group)
	}
	if r := doAuthedJSON(t, h, token, http.MethodPatch, "/api/groups/"+orderID, map[string]any{"parent_id": erpID}); r.Code != http.StatusOK {
		t.Fatalf("reattach under ERP = %d: %s", r.Code, r.Body.String())
	}

	// 8. Delete ERP Platform -> cascades Order Service and moves both sites safely back to Default
	rDel := doAuthedJSON(t, h, token, http.MethodDelete, "/api/groups/"+erpID, nil)
	if rDel.Code != http.StatusOK {
		t.Fatalf("delete ERP group = %d: %s", rDel.Code, rDel.Body.String())
	}
	var delResp struct {
		OK              bool     `json:"ok"`
		DeletedGroupIDs []string `json:"deleted_group_ids"`
		MovedSitesCount int      `json:"moved_sites_count"`
	}
	_ = json.Unmarshal(rDel.Body.Bytes(), &delResp)
	if !delResp.OK || len(delResp.DeletedGroupIDs) != 2 || delResp.MovedSitesCount != 2 {
		t.Fatalf("unexpected delete response: %+v", delResp)
	}

	// Both sites still exist and now belong to default group
	rSites := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites", nil)
	if rSites.Code != http.StatusOK {
		t.Fatalf("list sites after group delete = %d: %s", rSites.Code, rSites.Body.String())
	}
	var sitesAfter struct {
		Sites []struct {
			ID      string `json:"id"`
			GroupID string `json:"group_id"`
		} `json:"sites"`
	}
	_ = json.Unmarshal(rSites.Body.Bytes(), &sitesAfter)
	if len(sitesAfter.Sites) != 2 {
		t.Fatalf("expected 2 sites preserved, got %d", len(sitesAfter.Sites))
	}
	for _, st := range sitesAfter.Sites {
		if st.GroupID != store.DefaultGroupID {
			t.Fatalf("site %s expected group_id=default, got %q", st.ID, st.GroupID)
		}
	}
}
