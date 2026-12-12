package httpserver

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// deferredOpenAPIRoutes lists Phase 2 / Batch 2+ endpoints documented ahead of time in openapi.v1.yaml
// that are intentionally not yet mounted in Phase B Batch 1.
var deferredOpenAPIRoutes = map[string]bool{
	"POST /api/v1/work-orders/{id}/attachments/presign":        true,
	"GET /api/v1/platform/organizations/{id}/billing-records":  true,
	"POST /api/v1/platform/organizations/{id}/billing-records": true,
	"GET /api/v1/platform/app-versions":                        true,
	"POST /api/v1/platform/app-versions":                       true,
	"GET /api/v1/webhooks/whatsapp":                            true,
	"POST /api/v1/webhooks/whatsapp":                           true,
}

func TestOpenAPIContractRoutesMounted(t *testing.T) {
	specPath := filepath.Join("..", "..", "..", "contracts", "openapi", "openapi.v1.yaml")
	f, err := os.Open(specPath)
	if err != nil {
		t.Fatalf("open openapi.v1.yaml: %v", err)
	}
	defer f.Close()

	type route struct {
		method string
		path   string
	}

	var routes []route
	inPaths := false
	currentPath := ""
	methodSet := map[string]bool{
		"get": true, "post": true, "put": true, "patch": true, "delete": true,
	}

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "paths:" {
			inPaths = true
			continue
		}
		if inPaths && len(line) > 0 && line[0] != ' ' && line[0] != '#' {
			break
		}
		if !inPaths {
			continue
		}

		// Path entries are indented by exactly 2 spaces: "  /api/v1/...:"
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			currentPath = strings.TrimSuffix(strings.TrimSpace(line), ":")
			continue
		}
		// HTTP method entries are indented by exactly 4 spaces: "    get:"
		if currentPath != "" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			trimmed := strings.TrimSpace(line)
			if strings.HasSuffix(trimmed, ":") {
				m := strings.ToLower(strings.TrimSuffix(trimmed, ":"))
				if methodSet[m] {
					routes = append(routes, route{
						method: strings.ToUpper(m),
						path:   currentPath,
					})
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan openapi.v1.yaml: %v", err)
	}
	if len(routes) < 35 {
		t.Fatalf("expected at least 35 routes parsed from openapi.v1.yaml, got %d", len(routes))
	}

	router := NewRouterWithDeps(Dependencies{})
	paramPattern := regexp.MustCompile(`\{[^}]+\}`)

	for _, rt := range routes {
		key := rt.method + " " + rt.path
		if deferredOpenAPIRoutes[key] {
			continue
		}

		concretePath := paramPattern.ReplaceAllString(rt.path, "00000000-0000-0000-0000-000000000001")
		if rt.path == "/api/v1/public/track/{token}" || strings.HasPrefix(rt.path, "/api/v1/public/track/") {
			// Public tracking returns 404 TRACKING_TOKEN_NOT_FOUND (JSON) when mounted, whereas
			// an unregistered Go ServeMux route returns plain-text "404 page not found\n".
			req := httptest.NewRequest(rt.method, concretePath, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code == http.StatusMethodNotAllowed {
				t.Errorf("OpenAPI route %s returned 405 Method Not Allowed (not mounted)", key)
			}
			if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
				t.Errorf("OpenAPI route %s returned unregistered mux 404 page not found", key)
			}
			continue
		}

		req := httptest.NewRequest(rt.method, concretePath, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("OpenAPI route %s returned 405 Method Not Allowed (not mounted)", key)
		}
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Errorf("OpenAPI route %s returned unregistered mux 404 page not found", key)
		}
	}
}
