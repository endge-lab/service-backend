//go:build e2e

package e2e_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/endge-lab/service-backend/test/support"
	"github.com/gofiber/fiber/v2"
)

func TestBuiltReleaseCommitSnapshotAndRollback(t *testing.T) {
	for _, scope := range []string{"complete-model", "startup-composition"} {
		t.Run(scope, func(t *testing.T) { testBuiltReleaseCommitSnapshotAndRollback(t, scope) })
	}
}

func testBuiltReleaseCommitSnapshotAndRollback(t *testing.T, buildScope string) {
	database := postgresSuite.NewDatabase(t)
	app := support.NewTestApp(t, database, support.DevConfig())
	workspaceIdentity := "build-workspace"
	if buildScope == "startup-composition" {
		workspaceIdentity = "workspace-test"
	}
	createWorkspace(t, app, nil, workspaceIdentity)
	headers := map[string]string{"X-Endge-Workspace": workspaceIdentity}
	createQuery := func(identity string) {
		response := perform(t, app, http.MethodPost, "/api/v1/queries", map[string]any{"identity": identity, "displayName": identity, "source": "query {}", "sourceVersion": 2}, headers)
		assertStatus(t, response, fiber.StatusCreated)
		response.Body.Close()
	}
	state := func() map[string]any {
		response := perform(t, app, http.MethodGet, "/api/v1/domain", nil, headers)
		assertStatus(t, response, fiber.StatusOK)
		return objectField(t, objectField(t, decodeObject(t, response), "workspace"), "state")
	}
	programID := "test-program"
	compilerVersion := "program-v4"
	raw := []byte(`{"format":"endge-bundle","version":1,"bundle":{"version":1,"programId":"test-program","compilerVersion":"program-v4","context":{},"catalog":{"folders":{},"documents":{}},"artifacts":{}}}`)
	if buildScope == "startup-composition" {
		program, err := os.ReadFile("../../internal/usecase/releases/testdata/startup-bundle.json")
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(program, &decoded); err != nil {
			t.Fatal(err)
		}
		programID = decoded["programId"].(string)
		compilerVersion = decoded["compilerVersion"].(string)
		raw, err = json.Marshal(map[string]any{"format": "endge-bundle", "version": 1, "bundle": json.RawMessage(program)})
		if err != nil {
			t.Fatal(err)
		}
	}
	var zipped bytes.Buffer
	writer := gzip.NewWriter(&zipped)
	_, _ = writer.Write(raw)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	metadata := func(state map[string]any) map[string]any {
		return map[string]any{"identity": "built-release", "displayName": "Built release", "description": "Комментарий к релизу", "workspaceId": state["id"], "generation": state["generation"], "headSequence": state["headSequence"], "commitMessage": "Build source", "buildMetadata": map[string]any{"version": 1, "programId": programID, "compilerVersion": compilerVersion, "runtime": "ts-browser", "scope": buildScope, "contextMode": "effective-context", "includeAst": false, "fileFormat": "gzip", "profile": map[string]any{"identity": "profile", "displayName": "Original profile", "revision": 3}}}
	}
	upload := func(value map[string]any, data []byte) *http.Response {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		encoded, _ := json.Marshal(value)
		if err := form.WriteField("metadata", string(encoded)); err != nil {
			t.Fatal(err)
		}
		file, err := form.CreateFormFile("bundle", "program.gz")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(data); err != nil {
			t.Fatal(err)
		}
		if err = form.Close(); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/releases/from-build", &body)
		request.Header.Set("Content-Type", form.FormDataContentType())
		request.Header.Set("X-Endge-Workspace", workspaceIdentity)
		response, err := app.Test(request, 15000)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	createQuery("built-source")
	input := metadata(state())
	response := upload(input, zipped.Bytes())
	assertStatus(t, response, fiber.StatusCreated)
	release := decodeObject(t, response)
	if release["description"] != "Комментарий к релизу" {
		t.Fatalf("description lost: %#v", release)
	}
	build := objectField(t, release, "buildMetadata")
	if numberField(t, build, "sizeBytes") != zipped.Len() || len(stringField(t, build, "checksum")) != 64 {
		t.Fatalf("invalid binary metadata: %#v", build)
	}
	sourceID := stringField(t, release, "sourceCommitId")
	exported := perform(t, app, http.MethodGet, "/api/v1/releases/built-release/bundle", nil, headers)
	assertStatus(t, exported, fiber.StatusOK)
	body, _ := io.ReadAll(exported.Body)
	exported.Body.Close()
	if !bytes.Equal(body, zipped.Bytes()) {
		t.Fatal("stored Bundle changed")
	}
	if buildScope == "startup-composition" {
		testReleaseDownloadLink(t, database, workspaceIdentity, zipped.Bytes())
	}
	snapshot := perform(t, app, http.MethodGet, "/api/v1/releases/built-release/export", nil, headers)
	assertStatus(t, snapshot, fiber.StatusOK)
	snapshot.Body.Close()
	list := perform(t, app, http.MethodGet, "/api/v1/releases", nil, headers)
	assertStatus(t, list, fiber.StatusOK)
	listBody, _ := io.ReadAll(list.Body)
	list.Body.Close()
	if bytes.Contains(listBody, []byte("compiled_bundle")) || bytes.Contains(listBody, []byte("\"data\"")) {
		t.Fatal("list loaded binary or snapshot")
	}
	// Existing source commit is reused and remains valid after later model changes.
	input["identity"] = "same-commit"
	input["sourceCommitId"] = sourceID
	reused := upload(input, zipped.Bytes())
	assertStatus(t, reused, fiber.StatusCreated)
	if stringField(t, decodeObject(t, reused), "sourceCommitId") != sourceID {
		t.Fatal("commit was not reused")
	}
	createQuery("later-source")
	next := metadata(state()) // duplicate release identity forces rollback after optional commit creation.
	var before, after int
	if err := database.Pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_commits`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	conflict := upload(next, zipped.Bytes())
	assertStatus(t, conflict, fiber.StatusConflict)
	conflict.Body.Close()
	if err := database.Pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_commits`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("failed release left an orphan commit")
	}
	next["identity"] = "mismatch"
	next["sourceCommitId"] = sourceID
	mismatch := upload(next, zipped.Bytes())
	assertStatus(t, mismatch, fiber.StatusConflict)
	mismatch.Body.Close()
	damaged := upload(next, zipped.Bytes()[:zipped.Len()-3])
	assertStatus(t, damaged, fiber.StatusBadRequest)
	damaged.Body.Close()
	// The original legacy endpoint still creates a snapshot-only release.
	legacy := perform(t, app, http.MethodPost, "/api/v1/releases", map[string]any{"identity": "legacy", "displayName": "Legacy", "sourceCommitId": sourceID}, headers)
	assertStatus(t, legacy, fiber.StatusCreated)
	if value := decodeObject(t, legacy)["buildMetadata"]; value != nil {
		t.Fatalf("legacy build metadata: %#v", value)
	}
	absent := perform(t, app, http.MethodGet, "/api/v1/releases/legacy/bundle", nil, headers)
	assertStatus(t, absent, fiber.StatusNotFound)
	absent.Body.Close()
	legacyToken := perform(t, app, http.MethodPost, "/api/v1/releases/legacy/download-token", nil, headers)
	assertStatus(t, legacyToken, fiber.StatusNotFound)
	legacyToken.Body.Close()
}

func testReleaseDownloadLink(t *testing.T, database *support.TestDatabase, workspaceIdentity string, bundle []byte) {
	t.Helper()
	provider := support.NewIdentityProvider(t)
	app := support.NewTestApp(t, database, support.OIDCConfig(provider))
	admin := bearer(provider.Token(t, support.TokenInput{Subject: "link-admin", Username: "link-admin", Groups: []string{"endge-platform-admins"}}))
	viewer := bearer(provider.Token(t, support.TokenInput{Subject: "link-viewer", Username: "link-viewer"}))
	_ = currentUserID(t, app, admin)
	putMembership(t, app, admin, workspaceIdentity, currentUserID(t, app, viewer), "viewer")
	admin = workspaceHeaders(admin, workspaceIdentity)
	viewer = workspaceHeaders(viewer, workspaceIdentity)

	const releasePath = "/api/v1/releases/built-release"
	const tokenPath = releasePath + "/download-token"
	const bundlePath = releasePath + "/bundle"
	const downloadPath = bundlePath + "?token="
	checkStatus := func(method, path string, headers map[string]string, status int) {
		t.Helper()
		response := perform(t, app, method, path, nil, headers)
		defer response.Body.Close()
		assertStatus(t, response, status)
	}
	issue := func() string {
		t.Helper()
		response := perform(t, app, http.MethodPost, tokenPath, nil, admin)
		assertStatus(t, response, fiber.StatusCreated)
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("issued credential must not be cached")
		}
		value := decodeObject(t, response)
		if _, exists := value["expiresAt"]; exists {
			t.Fatal("new release links must not expire")
		}
		return stringField(t, value, "token")
	}
	current := func() map[string]any {
		t.Helper()
		response := perform(t, app, http.MethodGet, tokenPath, nil, admin)
		assertStatus(t, response, fiber.StatusOK)
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("current credential must not be cached")
		}
		return decodeObject(t, response)
	}

	checkStatus(http.MethodGet, tokenPath, nil, fiber.StatusUnauthorized)
	checkStatus(http.MethodGet, tokenPath, viewer, fiber.StatusForbidden)
	checkStatus(http.MethodPost, tokenPath, nil, fiber.StatusUnauthorized)
	checkStatus(http.MethodPost, tokenPath, viewer, fiber.StatusForbidden)
	checkStatus(http.MethodDelete, tokenPath, viewer, fiber.StatusForbidden)
	checkStatus(http.MethodPost, "/api/v1/releases/last/download-token", admin, fiber.StatusNotFound)
	checkStatus(http.MethodGet, releasePath+"/export", nil, fiber.StatusUnauthorized)
	checkStatus(http.MethodGet, bundlePath, nil, fiber.StatusUnauthorized)
	checkStatus(http.MethodGet, bundlePath, viewer, fiber.StatusOK)
	checkStatus(http.MethodGet, downloadPath, viewer, fiber.StatusNotFound)
	if len(current()) != 0 {
		t.Fatal("a release with no link must have an empty status")
	}
	first := issue()
	if stringField(t, current(), "token") != first {
		t.Fatal("opening the dialog must return the issued credential")
	}
	response := perform(t, app, http.MethodGet, downloadPath+first, nil, nil)
	assertStatus(t, response, fiber.StatusOK)
	got, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || !bytes.Equal(got, bundle) {
		t.Fatal("link did not deliver exact Bundle bytes")
	}
	if response.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatal("secret download URL must not be cached")
	}
	checkStatus(http.MethodGet, "/api/v1/releases/wrong-release/bundle?token="+first, nil, fiber.StatusNotFound)
	checkStatus(http.MethodGet, downloadPath+first+"&token="+first, nil, fiber.StatusBadRequest)
	checkStatus(http.MethodGet, releasePath+"/export?token="+first, nil, fiber.StatusUnauthorized)
	second := issue()
	if stringField(t, current(), "token") != second {
		t.Fatal("current token must reflect rotation")
	}
	checkStatus(http.MethodGet, downloadPath+first, nil, fiber.StatusNotFound)
	checkStatus(http.MethodGet, downloadPath+second, nil, fiber.StatusOK)
	checkStatus(http.MethodDelete, tokenPath, admin, fiber.StatusNoContent)
	checkStatus(http.MethodGet, downloadPath+second, nil, fiber.StatusNotFound)
	if len(current()) != 0 {
		t.Fatal("revoked token must not be returned")
	}

	legacy := issue()
	hash := sha256.Sum256([]byte(legacy))
	if _, err := database.Pool.Exec(t.Context(), "UPDATE release_download_tokens SET token_ciphertext = NULL, expires_at = now() + interval '30 days' WHERE token_hash = $1", hash[:]); err != nil {
		t.Fatal(err)
	}
	value := current()
	if _, exists := value["token"]; exists || stringField(t, value, "expiresAt") == "" {
		t.Fatal("a legacy link must expose its expiry without the original secret")
	}
	checkStatus(http.MethodGet, downloadPath+legacy, nil, fiber.StatusOK)
	if _, err := database.Pool.Exec(t.Context(), "UPDATE release_download_tokens SET expires_at = now() - interval '1 second' WHERE token_hash = $1", hash[:]); err != nil {
		t.Fatal(err)
	}
	checkStatus(http.MethodGet, downloadPath+legacy, nil, fiber.StatusNotFound)
	if len(current()) != 0 {
		t.Fatal("an expired link must have an empty status")
	}
}
