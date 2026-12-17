//go:build e2e

package e2e_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/endge-lab/service-backend/test/support"
)

// TestLiveDomainCache проверяет HTTP-ревалидацию и проверку доступа к снимку.
func TestLiveDomainCache(t *testing.T) {
	const endpoint = "/api/v1/domain"
	const workspace = "live-cache"
	const origin = "http://configurator.test"

	database := postgresSuite.NewDatabase(t)
	provider := support.NewIdentityProvider(t)
	cfg := support.OIDCConfig(provider)
	cfg.HTTP.CORSAllowedOrigins = origin
	app := support.NewTestApp(t, database, cfg)
	platform := support.TokenInput{Subject: "platform", Username: "platform", DisplayName: "Original name", Groups: []string{"endge-platform-admins"}}
	adminHeaders := bearer(provider.Token(t, platform))
	integration := perform(t, app, http.MethodPost, "/api/v1/integrations", map[string]any{
		"identity": "original-integration", "displayName": "Integration", "version": "1.0.0",
	}, adminHeaders)
	assertStatus(t, integration, http.StatusCreated)
	integrationETag := integration.Header.Get("ETag")
	integration.Body.Close()
	createdWorkspace := perform(t, app, http.MethodPost, "/api/v1/workspaces", map[string]any{
		"identity": workspace, "displayName": workspace, "dataMode": "development",
		"installedIntegrations": []map[string]any{{"identity": "original-integration", "version": "1.0.0"}},
	}, adminHeaders)
	assertStatus(t, createdWorkspace, http.StatusCreated)
	createdWorkspace.Body.Close()

	viewerHeaders := workspaceHeaders(bearer(provider.Token(t, support.TokenInput{Subject: "viewer", Username: "viewer"})), workspace)
	viewerID := currentUserID(t, app, viewerHeaders)
	putMembership(t, app, adminHeaders, workspace, viewerID, "viewer")
	viewerHeaders["Origin"] = origin

	assertCacheHeaders := func(response *http.Response) string {
		t.Helper()
		if got := response.Header.Get("Cache-Control"); got != "private, no-cache" {
			t.Fatalf("Cache-Control=%q, want private, no-cache", got)
		}
		vary := strings.Split(response.Header.Get("Vary"), ",")
		for _, field := range []string{"Origin", "X-Endge-Workspace", "Authorization", "Cookie"} {
			if !slices.ContainsFunc(vary, func(value string) bool { return strings.EqualFold(strings.TrimSpace(value), field) }) {
				t.Fatalf("Vary=%v missing %s", vary, field)
			}
		}
		if got := response.Header.Get("Access-Control-Allow-Origin"); got != origin {
			t.Fatalf("Access-Control-Allow-Origin=%q, want %q", got, origin)
		}
		etag := response.Header.Get("ETag")
		if etag == "" {
			t.Fatal("missing domain ETag")
		}
		return etag
	}
	first := perform(t, app, http.MethodGet, endpoint, nil, viewerHeaders)
	assertStatus(t, first, http.StatusOK)
	firstETag := assertCacheHeaders(first)
	firstState := objectField(t, objectField(t, decodeObject(t, first), "workspace"), "state")

	viewerHeaders["If-None-Match"] = firstETag
	unchanged := perform(t, app, http.MethodGet, endpoint, nil, viewerHeaders)
	defer unchanged.Body.Close()
	assertStatus(t, unchanged, http.StatusNotModified)
	if got := assertCacheHeaders(unchanged); got != firstETag {
		t.Fatalf("304 ETag=%q, want %q", got, firstETag)
	}
	if body, err := io.ReadAll(unchanged.Body); err != nil || len(body) != 0 {
		t.Fatalf("304 body=%q err=%v, want empty body", body, err)
	}

	// Updated actor metadata is visible in the snapshot without a new workspace revision.
	platform.DisplayName = "Updated name"
	adminHeaders = bearer(provider.Token(t, platform))
	_ = currentUserID(t, app, adminHeaders)
	changed := perform(t, app, http.MethodGet, endpoint, nil, viewerHeaders)
	assertStatus(t, changed, http.StatusOK)
	changedETag := assertCacheHeaders(changed)
	if changedETag == firstETag {
		t.Fatal("changed snapshot reused its previous ETag")
	}
	changedState := objectField(t, objectField(t, decodeObject(t, changed), "workspace"), "state")
	if numberField(t, changedState, "headSequence") != numberField(t, firstState, "headSequence") {
		t.Fatal("actor update unexpectedly changed the workspace head sequence")
	}
	if got := stringField(t, objectField(t, changedState, "createdBy"), "displayName"); got != platform.DisplayName {
		t.Fatalf("createdBy.displayName=%q, want %q", got, platform.DisplayName)
	}

	viewerHeaders["If-None-Match"] = changedETag
	renamed := perform(t, app, http.MethodPatch, "/api/v1/integrations/original-integration", map[string]any{
		"identity": "renamed-integration",
	}, withIfMatch(adminHeaders, integrationETag))
	assertStatus(t, renamed, http.StatusOK)
	renamed.Body.Close()
	changedBinding := perform(t, app, http.MethodGet, endpoint, nil, viewerHeaders)
	assertStatus(t, changedBinding, http.StatusOK)
	bindingETag := assertCacheHeaders(changedBinding)
	boundSnapshot := decodeObject(t, changedBinding)
	bindings, ok := boundSnapshot["installedIntegrations"].([]any)
	if !ok || len(bindings) != 1 {
		t.Fatalf("installedIntegrations=%v, want renamed-integration", bindings)
	}
	binding, ok := bindings[0].(map[string]any)
	if !ok || binding["identity"] != "renamed-integration" {
		t.Fatalf("integration binding=%v, want renamed-integration", bindings[0])
	}
	if bindingETag == changedETag {
		t.Fatal("integration rename reused the previous ETag")
	}

	viewerHeaders["If-None-Match"] = bindingETag
	createdQuery := perform(t, app, http.MethodPost, "/api/v1/queries", map[string]any{
		"identity": "live-cache-query", "displayName": "Query", "source": "query {}", "sourceVersion": 2,
	}, workspaceHeaders(adminHeaders, workspace))
	assertStatus(t, createdQuery, http.StatusCreated)
	createdQuery.Body.Close()
	changedDocuments := perform(t, app, http.MethodGet, endpoint, nil, viewerHeaders)
	assertStatus(t, changedDocuments, http.StatusOK)
	documentsETag := assertCacheHeaders(changedDocuments)
	changedDocuments.Body.Close()
	if documentsETag == bindingETag {
		t.Fatal("document mutation reused the previous ETag")
	}

	viewerHeaders["If-None-Match"] = documentsETag
	unauthenticated := cloneHeaders(viewerHeaders)
	delete(unauthenticated, "Authorization")
	denied := perform(t, app, http.MethodGet, endpoint, nil, unauthenticated)
	assertStatus(t, denied, http.StatusUnauthorized)
	denied.Body.Close()

	removed := perform(t, app, http.MethodDelete, "/api/v1/workspaces/"+workspace+"/members/"+viewerID, nil, adminHeaders)
	assertStatus(t, removed, http.StatusNoContent)
	removed.Body.Close()
	forbidden := perform(t, app, http.MethodGet, endpoint, nil, viewerHeaders)
	assertStatus(t, forbidden, http.StatusForbidden)
	forbidden.Body.Close()
}
