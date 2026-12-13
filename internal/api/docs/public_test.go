package docs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The public spec must hold only developer (API-key) operations.
func TestPublicSpecHidesDashboardEndpoints(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(openAPIServed, &doc); err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	for path := range paths {
		for _, internal := range []string{"/auth/", "/orgs", "/billing/", "/cli/", "/me", "/avatars/"} {
			if strings.HasPrefix(path, internal) {
				t.Errorf("public spec shows dashboard endpoint %s", path)
			}
		}
	}
	for _, want := range []string{"/emails", "/domains", "/webhooks", "/usage"} {
		if _, ok := paths[want]; !ok {
			t.Errorf("public spec is missing developer endpoint %s", want)
		}
	}
	servers := doc["servers"].([]any)
	if len(servers) != 1 || servers[0].(map[string]any)["url"] != "/v1" {
		t.Errorf("servers = %v, want only the relative /v1", servers)
	}
	schemes := doc["components"].(map[string]any)["securitySchemes"].(map[string]any)
	if len(schemes) != 1 || schemes["ApiKeyAuth"] == nil {
		t.Errorf("security schemes = %v, want only ApiKeyAuth", schemes)
	}
	body := string(openAPIServed)
	for _, leak := range []string{"SignUpRequest", "HumanAuth", "DashboardSession", "Swagger"} {
		if strings.Contains(body, leak) {
			t.Errorf("public spec still mentions %q", leak)
		}
	}
}

// The /docs page loads nothing from other sites and runs no scripts.
func TestDocsPageIsSelfContained(t *testing.T) {
	rec := httptest.NewRecorder()
	ServeDocs(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	page := rec.Body.String()
	if strings.Contains(strings.ToLower(page), "<script") {
		t.Error("docs page has a script")
	}
	for _, ext := range []string{"unpkg.com", "jsdelivr", "cdn.", "src=\"http", "href=\"http"} {
		if strings.Contains(page, ext) {
			t.Errorf("docs page loads %q from another site", ext)
		}
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	for _, want := range []string{"/v1/emails", "Send an email", "Authorization: Bearer $MAILX_API_KEY"} {
		if !strings.Contains(page, want) {
			t.Errorf("docs page is missing %q", want)
		}
	}
	if strings.Contains(page, "/v1/auth/login") {
		t.Error("docs page shows a dashboard endpoint")
	}
}
