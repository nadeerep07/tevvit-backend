package transport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/modules/producttour/application"
)

func TestProductTourHTTP_TenantAndUserIsolation(t *testing.T) {
	repo := application.NewInMemoryRepository()
	svc := application.NewService(repo)

	currentOrg := "org-alpha"
	currentUser := "user-1"

	h := Handler{
		Service: svc,
		ResolveIdentity: func(_ *http.Request) (string, string, bool) {
			return currentOrg, currentUser, true
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/product-tours/progress", h.GetProgress)
	mux.HandleFunc("PUT /api/v1/product-tours/{tourId}/progress", h.PutProgress)

	// 1. Save progress for user-1 in org-alpha
	body := bytes.NewBufferString(`{"app_id":"shop_web","tour_version":1,"status":"COMPLETED","last_completed_step_id":"workorders.create"}`)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/product-tours/shop.introduction/progress", body)
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200; body=%s", putRec.Code, putRec.Body.String())
	}

	// 2. Verify user-1 in org-alpha sees 1 completed tour
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/product-tours/progress?app_id=shop_web", nil)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", getRec.Code)
	}
	var resp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("expected 1 item for org-alpha/user-1, got %d", len(resp.Items))
	}

	// 3. Switch to org-beta -> MUST see 0 items (strict tenant isolation)
	currentOrg = "org-beta"
	getRecBeta := httptest.NewRecorder()
	mux.ServeHTTP(getRecBeta, httptest.NewRequest(http.MethodGet, "/api/v1/product-tours/progress?app_id=shop_web", nil))
	var respBeta struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(getRecBeta.Body.Bytes(), &respBeta)
	if len(respBeta.Items) != 0 {
		t.Fatalf("tenant leak: org-beta saw %d items from org-alpha", len(respBeta.Items))
	}
}
