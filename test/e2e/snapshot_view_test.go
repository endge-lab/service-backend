//go:build e2e

package e2e_test

import (
	"net/http"
	"testing"
)

// TestApplicationSnapshotView проверяет состав snapshot для запуска приложения:
// без удалённых документов и содержимого Mock, с отдельным ETag и прежним ответом без параметра.
func TestApplicationSnapshotView(t *testing.T) {
	fixture := newServiceAPIFixture(t)
	const content = `{"rows":["VIEW_PAYLOAD"]}`
	for _, identity := range []string{"view-active", "view-deleted"} {
		created := perform(t, fixture.app, http.MethodPost, "/api/v1/mocks", map[string]any{
			"identity": identity, "displayName": identity, "contentSource": "document", "contentType": "application/json", "source": content,
		}, fixture.workspaceAdmin)
		assertStatus(t, created, http.StatusCreated)
		etag := created.Header.Get("ETag")
		created.Body.Close()
		if identity == "view-deleted" {
			headers := cloneHeaders(fixture.workspaceAdmin)
			headers["If-Match"] = etag
			deleted := perform(t, fixture.app, http.MethodDelete, "/api/v1/mocks/"+identity, nil, headers)
			if deleted.StatusCode >= http.StatusBadRequest {
				t.Fatalf("delete status=%d", deleted.StatusCode)
			}
			deleted.Body.Close()
		}
	}
	release := createReleaseForRead(t, fixture)

	read := func(url string) (map[string]map[string]any, string) {
		t.Helper()
		response := perform(t, fixture.app, http.MethodGet, url, nil, fixture.viewer)
		assertStatus(t, response, http.StatusOK)
		etag := response.Header.Get("ETag")
		mocks := map[string]map[string]any{}
		for _, raw := range objectField(t, decodeObject(t, response), "documents")["mocks"].([]any) {
			mock := raw.(map[string]any)
			mocks[mock["identity"].(string)] = mock
		}
		return mocks, etag
	}

	for _, endpoint := range []struct {
		url         string
		hasArchived bool
	}{{"/api/v1/domain", true}, {"/api/v1/releases/" + release + "/export", false}} {
		full, fullETag := read(endpoint.url)
		if full["view-active"]["source"] != content || full["view-active"]["contentDeferred"] != nil || (full["view-deleted"] != nil) != endpoint.hasArchived {
			t.Fatalf("%s: full snapshot changed: %v", endpoint.url, full)
		}
		view, viewETag := read(endpoint.url + "?view=application")
		if _, found := view["view-active"]["source"]; found || view["view-active"]["contentDeferred"] != true || view["view-deleted"] != nil {
			t.Fatalf("%s: unexpected application view: %v", endpoint.url, view)
		}
		if viewETag == fullETag {
			t.Fatalf("%s: both views share ETag %s", endpoint.url, viewETag)
		}

		headers := cloneHeaders(fixture.viewer)
		headers["If-None-Match"] = viewETag
		unchanged := perform(t, fixture.app, http.MethodGet, endpoint.url+"?view=application", nil, headers)
		assertStatus(t, unchanged, http.StatusNotModified)
		unchanged.Body.Close()
		other := perform(t, fixture.app, http.MethodGet, endpoint.url, nil, headers)
		assertStatus(t, other, http.StatusOK)
		other.Body.Close()
		invalid := perform(t, fixture.app, http.MethodGet, endpoint.url+"?view=unknown", nil, fixture.viewer)
		assertStatus(t, invalid, http.StatusBadRequest)
		invalid.Body.Close()
	}

	loaded := perform(t, fixture.app, http.MethodGet, "/api/v1/mocks/view-active", nil, fixture.viewer)
	assertStatus(t, loaded, http.StatusOK)
	if decodeObject(t, loaded)["source"] != content {
		t.Fatal("mock content must stay readable on its own endpoint")
	}
}
