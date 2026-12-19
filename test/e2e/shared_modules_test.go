//go:build e2e

package e2e_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// TestSharedModulesEndToEnd covers ownership, publication, subscriptions, the
// live domain with ETag, history, archive, workspace restore, usage and transfer.
func TestSharedModulesEndToEnd(t *testing.T) {
	fixture := newServiceAPIFixture(t)
	app := fixture.app
	platform := cloneHeaders(fixture.platform)
	delete(platform, "X-Endge-Workspace")
	viewer := cloneHeaders(fixture.viewer)
	delete(viewer, "X-Endge-Workspace")

	// A second workspace administered by the same workspace admin.
	second := "service-api-second"
	createWorkspace(t, app, platform, second)
	adminID := currentUserID(t, app, fixture.workspaceAdmin)
	putMembership(t, app, platform, second, adminID, "admin")
	adminA := fixture.workspaceAdmin
	adminB := workspaceHeaders(fixture.workspaceAdmin, second)

	// --- Catalog card and authorization ---
	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/modules", map[string]any{"identity": "vocabs-service", "name": "Справочники"}, nil), http.StatusUnauthorized)
	assertErrorCode(t, perform(t, app, http.MethodPost, "/api/v1/modules", map[string]any{"identity": "vocabs-service", "name": "Справочники"}, viewer), http.StatusForbidden, "module_platform_admin_required")
	created := perform(t, app, http.MethodPost, "/api/v1/modules", map[string]any{"identity": "vocabs-service", "name": "Справочники"}, platform)
	assertStatus(t, created, http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/modules", map[string]any{"identity": "unused-module", "name": "Не подключён"}, platform), http.StatusCreated)

	// --- Folders: nesting, owner check, cycle ---
	base := "/api/v1/modules/vocabs-service"
	assertStatus(t, perform(t, app, http.MethodPost, base+"/folders", map[string]any{"identity": "catalogs", "displayName": "Каталоги"}, platform), http.StatusCreated)
	nested := perform(t, app, http.MethodPost, base+"/folders", map[string]any{"identity": "airports", "displayName": "Аэропорты", "parentIdentity": "catalogs"}, platform)
	assertStatus(t, nested, http.StatusCreated)
	assertErrorCode(t, perform(t, app, http.MethodPost, base+"/folders", map[string]any{"identity": "x", "displayName": "X", "parentIdentity": "missing"}, platform), http.StatusBadRequest, "module_folder_parent_invalid")
	cycle := cloneHeaders(platform)
	cycle["If-Match"] = `"1"`
	assertErrorCode(t, perform(t, app, http.MethodPatch, base+"/folders/catalogs", map[string]any{"identity": "catalogs", "displayName": "Каталоги", "parentIdentity": "airports"}, cycle), http.StatusBadRequest, "module_folder_cycle")
	assertErrorCode(t, perform(t, app, http.MethodPost, base+"/folders", map[string]any{"identity": "airports", "displayName": "Дубль"}, platform), http.StatusConflict, "module_revision_conflict")

	// --- Documents with the shared contract, exports and internal dependencies ---
	typeBody := map[string]any{"identity": "Airport", "displayName": "Аэропорт", "folderIdentity": "airports", "exported": true, "source": "defineType({ fields: { code: field('String') } })", "sourceVersion": 1}
	assertStatus(t, perform(t, app, http.MethodPost, base+"/documents/types", typeBody, platform), http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodPost, base+"/documents/queries", map[string]any{"identity": "airports-source", "displayName": "Источник", "folderIdentity": "airports", "source": "query {}", "sourceVersion": 2}, platform), http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodPost, base+"/documents/compositions", map[string]any{"identity": "airport-catalog", "displayName": "Каталог", "folderIdentity": "catalogs", "exported": true, "source": "defineComposition({ runtimes: { list: query('airports-source') } })", "sourceVersion": 1}, platform), http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodPost, base+"/documents/compositions", map[string]any{"identity": "scratch", "displayName": "Черновой", "source": "defineComposition({})", "sourceVersion": 1}, platform), http.StatusCreated)
	assertErrorCode(t, perform(t, app, http.MethodPost, base+"/documents/auth-profiles", map[string]any{"identity": "secret", "displayName": "X"}, platform), http.StatusBadRequest, "module_collection_unsupported")
	assertErrorCode(t, perform(t, app, http.MethodPost, base+"/documents/types", map[string]any{"identity": "a:b", "displayName": "X", "source": "defineType({})", "sourceVersion": 1}, platform), http.StatusBadRequest, "module_document_identity_invalid")
	assertErrorCode(t, perform(t, app, http.MethodPost, base+"/documents/types", typeBody, platform), http.StatusConflict, "module_revision_conflict")
	assertStatus(t, perform(t, app, http.MethodGet, base+"/state", nil, viewer), http.StatusForbidden)

	// Optimistic locking on a document.
	stale := cloneHeaders(platform)
	stale["If-Match"] = `"9"`
	assertErrorCode(t, perform(t, app, http.MethodPatch, base+"/documents/types/Airport", map[string]any{"displayName": "X"}, stale), http.StatusConflict, "module_revision_conflict")

	// Declarative TimelineChart preset as a resource.
	preset := map[string]any{"kind": "timeline-preset", "contract": "timeline-preset", "label": "Загрузка ресурсов", "definition": map[string]any{"name": "resource-load", "options": map[string]any{"tasks": map[string]any{"height": 24}}}}
	assertStatus(t, perform(t, app, http.MethodPut, base+"/resources/resource-load", preset, platform), http.StatusCreated)
	assertErrorCode(t, perform(t, app, http.MethodPut, base+"/resources/bad-kind", map[string]any{"kind": "renderer", "contract": "timeline-preset", "label": "X"}, platform), http.StatusBadRequest, "module_resource_contract_invalid")

	// --- Commit: a checkpoint of the live state, idempotent repeat, sequence guard ---
	state := perform(t, app, http.MethodGet, base+"/state", nil, platform)
	assertStatus(t, state, http.StatusOK)
	sequenceETag := state.Header.Get("ETag")
	if !decodeObject(t, state)["hasUncommittedChanges"].(bool) {
		t.Fatal("a new module must have changes after the last (missing) commit")
	}
	publish := cloneHeaders(platform)
	assertStatus(t, perform(t, app, http.MethodPost, base+"/commits", map[string]any{"message": "x"}, publish), http.StatusPreconditionRequired)
	publish["If-Match"] = sequenceETag
	first := perform(t, app, http.MethodPost, base+"/commits", map[string]any{"message": "Первый коммит"}, publish)
	assertStatus(t, first, http.StatusCreated)
	firstCommit := stringField(t, decodeObject(t, first), "id")
	repeat := perform(t, app, http.MethodPost, base+"/commits", map[string]any{"message": "Повтор"}, publish)
	assertStatus(t, repeat, http.StatusOK)
	if value := decodeObject(t, repeat); value["created"].(bool) || value["id"] != firstCommit {
		t.Fatal("repeating a commit without changes must return the last commit")
	}

	// --- Connect: workspace admin of own workspace only, revision guard, idempotent ---
	revisionA := workspaceRevision(t, app, adminA)
	assertStatus(t, perform(t, app, http.MethodPut, "/api/v1/workspace-modules/vocabs-service", nil, adminA), http.StatusPreconditionRequired)
	viewerConnect := cloneHeaders(fixture.viewer)
	viewerConnect["If-Match"] = fmt.Sprintf(`"%d"`, revisionA)
	assertErrorCode(t, perform(t, app, http.MethodPut, "/api/v1/workspace-modules/vocabs-service", nil, viewerConnect), http.StatusForbidden, "workspace_admin_required")
	outsider := workspaceHeaders(fixture.workspaceAdmin, fixture.isolatedWorkspace)
	outsider["If-Match"] = `"1"`
	assertStatus(t, perform(t, app, http.MethodPut, "/api/v1/workspace-modules/vocabs-service", nil, outsider), http.StatusForbidden)
	connect(t, app, adminA, "vocabs-service")
	connect(t, app, adminB, "vocabs-service")
	again := cloneHeaders(adminA)
	again["If-Match"] = fmt.Sprintf(`"%d"`, workspaceRevision(t, app, adminA))
	if decodeObject(t, perform(t, app, http.MethodPut, "/api/v1/workspace-modules/vocabs-service", nil, again))["changed"].(bool) {
		t.Fatal("connect must be idempotent")
	}
	staleConnect := cloneHeaders(adminA)
	staleConnect["If-Match"] = `"1"`
	assertErrorCode(t, perform(t, app, http.MethodDelete, "/api/v1/workspace-modules/vocabs-service", nil, staleConnect), http.StatusConflict, "revision_conflict")

	// --- Live domain: separate documents, delivered closure only, no unlinked modules ---
	for _, headers := range []map[string]string{fixture.viewer, adminB} {
		live := liveDomain(t, app, headers, "")
		assertStatus(t, live.response, http.StatusOK)
		modules := live.body["modules"].([]any)
		if len(modules) != 1 {
			t.Fatalf("expected exactly the connected module, got %d", len(modules))
		}
		module := modules[0].(map[string]any)
		documents := module["documents"].(map[string]any)
		if len(documents["types"].([]any)) != 1 || len(documents["queries"].([]any)) != 1 {
			t.Fatalf("exported type and delivered query expected: %v", documents)
		}
		for _, item := range documents["compositions"].([]any) {
			if item.(map[string]any)["identity"] == "scratch" {
				t.Fatal("private undelivered composition must not reach subscribers")
			}
		}
		for _, item := range live.body["documents"].(map[string]any)["types"].([]any) {
			if item.(map[string]any)["identity"] == "Airport" {
				t.Fatal("module documents must not be mixed into workspace documents")
			}
		}
	}

	// ETag: 200 -> 304 -> module change without workspace write -> 200 with the live state.
	initial := liveDomain(t, app, fixture.viewer, "")
	etag := initial.response.Header.Get("ETag")
	assertStatus(t, liveDomain(t, app, fixture.viewer, etag).response, http.StatusNotModified)
	patch := cloneHeaders(platform)
	patch["If-Match"] = `"1"`
	assertStatus(t, perform(t, app, http.MethodPatch, base+"/documents/types/Airport", map[string]any{"displayName": "Аэропорт (ИКАО)"}, patch), http.StatusOK)
	var changedETag string
	for _, headers := range []map[string]string{fixture.viewer, adminB} {
		updated := liveDomain(t, app, headers, etag)
		assertStatus(t, updated.response, http.StatusOK)
		changedETag = updated.response.Header.Get("ETag")
		module := updated.body["modules"].([]any)[0].(map[string]any)
		airport := module["documents"].(map[string]any)["types"].([]any)[0].(map[string]any)
		if airport["displayName"] != "Аэропорт (ИКАО)" {
			t.Fatal("subscribers must see a module change at once, without a commit or subscription change")
		}
	}
	uncommitted := decodeObject(t, perform(t, app, http.MethodGet, base+"/revisions?kind=document", nil, platform))
	if items := arrayField(t, uncommitted, "items"); items[0].(map[string]any)["committed"].(bool) || items[0].(map[string]any)["operation"] != "update" {
		t.Fatalf("the latest revision must be an uncommitted update: %v", items[0])
	}
	publish["If-Match"] = currentModuleETag(t, app, platform)
	republished := perform(t, app, http.MethodPost, base+"/commits", map[string]any{"message": "ИКАО"}, publish)
	assertStatus(t, republished, http.StatusCreated)
	secondCommit := stringField(t, decodeObject(t, republished), "id")
	// The commit only names the point: documents stay the same, the last commit reference moves.
	afterCommit := liveDomain(t, app, fixture.viewer, changedETag)
	assertStatus(t, afterCommit.response, http.StatusOK)
	if afterCommit.body["modules"].([]any)[0].(map[string]any)["commit"].(map[string]any)["id"] != secondCommit {
		t.Fatal("live view must reference the last commit")
	}

	// --- History: diff and restore as a new commit ---
	diff := perform(t, app, http.MethodGet, base+"/commits/"+secondCommit+"/diff", nil, platform)
	assertStatus(t, diff, http.StatusOK)
	if changes := arrayField(t, decodeObject(t, diff), "changes"); len(changes) != 1 {
		t.Fatalf("diff must contain only the changed type, got %v", changes)
	}
	restore := cloneHeaders(platform)
	restore["If-Match"] = currentModuleETag(t, app, platform)
	restored := perform(t, app, http.MethodPost, base+"/commits/"+firstCommit+"/restore", nil, restore)
	assertStatus(t, restored, http.StatusCreated)
	restoredBody := decodeObject(t, restored)
	if restoredBody["id"] == firstCommit || restoredBody["operation"] != "restore" || restoredBody["restoredFromId"] != firstCommit {
		t.Fatal("restore must create a new current commit with the old content")
	}
	commits := decodeObject(t, perform(t, app, http.MethodGet, base+"/commits", nil, platform))
	if numberField(t, commits, "total") != 3 {
		t.Fatalf("expected 3 commits, got %v", commits["total"])
	}

	// --- Revisions: every change is kept; a deleted resource comes back from its revision ---
	resource := decodeObject(t, perform(t, app, http.MethodGet, base+"/state", nil, platform))["resources"].([]any)[0].(map[string]any)
	removeResource := cloneHeaders(platform)
	removeResource["If-Match"] = fmt.Sprintf(`"%d"`, int(resource["revision"].(float64)))
	assertStatus(t, perform(t, app, http.MethodDelete, base+"/resources/resource-load", nil, removeResource), http.StatusOK)
	if resources := decodeObject(t, perform(t, app, http.MethodGet, base+"/state", nil, platform))["resources"].([]any); len(resources) != 0 {
		t.Fatal("deleted resource must leave the live state")
	}
	history := arrayField(t, decodeObject(t, perform(t, app, http.MethodGet, base+"/revisions?kind=resource&entity=resource-load", nil, platform)), "items")
	if len(history) < 2 || history[0].(map[string]any)["operation"] != "delete" {
		t.Fatalf("resource history must end with the delete: %v", history)
	}
	before := stringField(t, history[1].(map[string]any), "id")
	restoreRevision := cloneHeaders(platform)
	assertStatus(t, perform(t, app, http.MethodPost, base+"/revisions/"+before+"/restore", nil, restoreRevision), http.StatusPreconditionRequired)
	restoreRevision["If-Match"] = currentModuleETag(t, app, platform)
	assertStatus(t, perform(t, app, http.MethodPost, base+"/revisions/"+before+"/restore", nil, restoreRevision), http.StatusCreated)
	if resources := decodeObject(t, perform(t, app, http.MethodGet, base+"/state", nil, platform))["resources"].([]any); len(resources) != 1 {
		t.Fatal("restoring the revision before the delete must bring the resource back")
	}
	assertStatus(t, perform(t, app, http.MethodGet, base+"/revisions", nil, viewer), http.StatusForbidden)

	// --- Workspace commit restore restores links, never the module ---
	commitResponse := perform(t, app, http.MethodPost, "/api/v1/commits", map[string]any{"message": "с модулем", "expectedHeadSequence": headSequence(t, app, adminA)}, adminA)
	assertStatus(t, commitResponse, http.StatusCreated)
	workspaceCommit := stringField(t, decodeObject(t, commitResponse), "id")
	disconnect(t, app, adminA, "vocabs-service")
	if modules, _ := liveDomain(t, app, adminA, "").body["modules"].([]any); len(modules) != 0 {
		t.Fatal("disconnected module must disappear from the workspace domain")
	}
	restoreCommit := perform(t, app, http.MethodPost, "/api/v1/commits/"+workspaceCommit+"/restore", map[string]any{"expectedHeadSequence": headSequence(t, app, adminA)}, adminA)
	assertStatus(t, restoreCommit, http.StatusCreated)
	afterRestore := liveDomain(t, app, adminA, "").body["modules"].([]any)
	if len(afterRestore) != 1 || afterRestore[0].(map[string]any)["commit"].(map[string]any)["id"] != restoredBody["id"] {
		t.Fatal("workspace restore must restore the link and keep the module at its live state")
	}

	// --- Usage: visible workspaces only, connection without references is not a usage ---
	usage := decodeObject(t, perform(t, app, http.MethodGet, base+"/usage", nil, viewer))
	for _, item := range usage["items"].([]any) {
		if item.(map[string]any)["workspace"] == second {
			t.Fatal("usage must not reveal workspaces invisible to the caller")
		}
		if refs := item.(map[string]any)["references"].([]any); len(refs) != 0 {
			t.Fatal("connection without saved references is not a usage")
		}
	}

	// --- Archive: existing subscribers keep the snapshot, new connections are rejected ---
	card := perform(t, app, http.MethodGet, base, nil, platform)
	archive := cloneHeaders(platform)
	archive["If-Match"] = card.Header.Get("ETag")
	assertStatus(t, perform(t, app, http.MethodDelete, base, nil, archive), http.StatusOK)
	module := liveDomain(t, app, adminB, "").body["modules"].([]any)[0].(map[string]any)
	if module["archived"] != true || module["commit"] == nil {
		t.Fatal("archived module stays readable for existing subscribers")
	}
	third := "service-api-third"
	createWorkspace(t, app, platform, third)
	thirdHeaders := workspaceHeaders(fixture.platform, third)
	thirdHeaders["If-Match"] = fmt.Sprintf(`"%d"`, workspaceRevision(t, app, workspaceHeaders(fixture.platform, third)))
	assertErrorCode(t, perform(t, app, http.MethodPut, "/api/v1/workspace-modules/vocabs-service", nil, thirdHeaders), http.StatusConflict, "module_archived")
	card = perform(t, app, http.MethodGet, "/api/v1/modules?deleted=true", nil, platform)
	assertStatus(t, card, http.StatusOK)
}

// TestSharedModuleTransferIsAtomic checks "Move to module": success keeps id and
// history, and a name conflict leaves both owners unchanged.
func TestSharedModuleTransferIsAtomic(t *testing.T) {
	fixture := newServiceAPIFixture(t)
	app := fixture.app
	platform := cloneHeaders(fixture.platform)
	delete(platform, "X-Endge-Workspace")
	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/modules", map[string]any{"identity": "slot-ui", "name": "Slot UI"}, platform), http.StatusCreated)
	base := "/api/v1/modules/slot-ui"

	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/types", map[string]any{"identity": "Station", "displayName": "Станция", "source": "defineType({})", "sourceVersion": 1}, fixture.platform), http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/types", map[string]any{"identity": "Rule", "displayName": "Правило", "source": "defineType({})", "sourceVersion": 1}, fixture.platform), http.StatusCreated)
	composition := perform(t, app, http.MethodPost, "/api/v1/compositions", map[string]any{"identity": "board", "displayName": "Табло", "source": "defineComposition({})", "sourceVersion": 1}, fixture.platform)
	assertStatus(t, composition, http.StatusCreated)
	stationID := stringField(t, decodeObject(t, perform(t, app, http.MethodGet, "/api/v1/types/Station", nil, fixture.platform)), "id")

	// Rule already exists in the module: conflict must leave everything unchanged.
	assertStatus(t, perform(t, app, http.MethodPost, base+"/documents/types", map[string]any{"identity": "Rule", "displayName": "Правило", "source": "defineType({})", "sourceVersion": 1}, platform), http.StatusCreated)
	conflict := map[string]any{
		"requestId": uuid.NewString(), "expectedChangeSequence": changeSequence(t, app, platform, base),
		"documents": []map[string]any{{"type": "types", "identity": "Station", "revision": 1, "exported": true}, {"type": "types", "identity": "Rule", "revision": 1, "exported": true}},
		"rewrites":  []map[string]any{{"type": "compositions", "identity": "board", "revision": 1, "source": "defineComposition({ data: {} })"}},
	}
	assertErrorCode(t, perform(t, app, http.MethodPost, "/api/v1/workspace-modules/slot-ui/transfers/plan", conflict, fixture.platform), http.StatusConflict, "module_transfer_name_conflict")
	assertErrorCode(t, perform(t, app, http.MethodPost, "/api/v1/workspace-modules/slot-ui/transfers", conflict, fixture.platform), http.StatusConflict, "module_transfer_name_conflict")
	assertStatus(t, perform(t, app, http.MethodGet, "/api/v1/types/Station", nil, fixture.platform), http.StatusOK)
	if source := stringField(t, decodeObject(t, perform(t, app, http.MethodGet, "/api/v1/compositions/board", nil, fixture.platform)), "source"); source != "defineComposition({})" {
		t.Fatal("rewrite must not be applied after a failed transfer")
	}

	// Workspace editor without platform admin session cannot transfer.
	editorPlan := map[string]any{"requestId": uuid.NewString(), "expectedChangeSequence": changeSequence(t, app, platform, base), "documents": []map[string]any{{"type": "types", "identity": "Station", "revision": 1}}}
	assertErrorCode(t, perform(t, app, http.MethodPost, "/api/v1/workspace-modules/slot-ui/transfers", editorPlan, fixture.workspaceAdmin), http.StatusForbidden, "module_platform_admin_required")

	// Successful transfer: same id, carried history, rewrite and auto-connect.
	request := map[string]any{
		"requestId": uuid.NewString(), "expectedChangeSequence": changeSequence(t, app, platform, base),
		"documents": []map[string]any{{"type": "types", "identity": "Station", "revision": 1, "exported": true}},
		"rewrites":  []map[string]any{{"type": "compositions", "identity": "board", "revision": 1, "source": "defineComposition({ data: { station: field(type('slot-ui:Station')) } })"}},
	}
	plan := perform(t, app, http.MethodPost, "/api/v1/workspace-modules/slot-ui/transfers/plan", request, fixture.platform)
	assertStatus(t, plan, http.StatusOK)
	assertStatus(t, perform(t, app, http.MethodGet, "/api/v1/types/Station", nil, fixture.platform), http.StatusOK) // plan is a dry run
	done := perform(t, app, http.MethodPost, "/api/v1/workspace-modules/slot-ui/transfers", request, fixture.platform)
	assertStatus(t, done, http.StatusCreated)
	result := decodeObject(t, done)
	if result["connected"] != true || len(result["rewritten"].([]any)) != 1 {
		t.Fatalf("unexpected transfer result: %v", result)
	}
	// Retry with the same requestId returns the stored result without new effects.
	retry := perform(t, app, http.MethodPost, "/api/v1/workspace-modules/slot-ui/transfers", request, fixture.platform)
	assertStatus(t, retry, http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodGet, "/api/v1/types/Station", nil, fixture.platform), http.StatusNotFound)
	live := liveDomain(t, app, fixture.platform, "")
	module := live.body["modules"].([]any)[0].(map[string]any)
	moved := module["documents"].(map[string]any)["types"].([]any)
	found := false
	for _, item := range moved {
		value := item.(map[string]any)
		if value["identity"] == "Station" && value["state"].(map[string]any)["id"] == stationID {
			found = true
		}
	}
	if !found {
		t.Fatal("moved document keeps its logical id and is published to the workspace")
	}
	history := decodeObject(t, perform(t, app, http.MethodGet, base+"/documents/types/Station/history", nil, platform))
	if len(history["items"].([]any)) < 2 {
		t.Fatal("workspace history must be carried over to the module")
	}
	usage := decodeObject(t, perform(t, app, http.MethodGet, "/api/v1/workspace-modules/slot-ui/usage", nil, fixture.platform))
	if refs := usage["items"].([]any); len(refs) != 1 || refs[0].(map[string]any)["target"] != "slot-ui:Station" {
		t.Fatalf("rewritten reference must be reported as usage: %v", usage)
	}
}

// TestSharedModuleArtifactsRequirePlatformSession checks code publication rights
// and subscriber-only asset delivery.
func TestSharedModuleArtifactsRequirePlatformSession(t *testing.T) {
	fixture := newServiceAPIFixture(t)
	app := fixture.app
	platform := cloneHeaders(fixture.platform)
	delete(platform, "X-Endge-Workspace")
	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/modules", map[string]any{"identity": "slot-ui", "name": "Slot UI"}, platform), http.StatusCreated)
	archive := artifactZIP(t, "slot-ui")
	path := "/api/v1/modules/slot-ui/artifacts"

	adminNoWorkspace := cloneHeaders(fixture.workspaceAdmin)
	delete(adminNoWorkspace, "X-Endge-Workspace")
	assertStatus(t, uploadModule(t, app, path, adminNoWorkspace, nil, archive), http.StatusForbidden)
	secret, _ := createAccessToken(t, app, platform, map[string]any{"workspaceIdentity": fixture.workspace, "name": "agent", "scope": "write", "commit": true, "expiresAt": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)}, "write")
	assertErrorCode(t, uploadModule(t, app, path, bearer(secret), nil, archive), http.StatusForbidden, "access_token_route_forbidden")
	assertErrorCode(t, uploadModule(t, app, path, platform, nil, artifactZIP(t, "other-module")), http.StatusBadRequest, "module_artifact_invalid")

	first := uploadModule(t, app, path, platform, nil, archive)
	assertStatus(t, first, http.StatusCreated)
	artifactID := stringField(t, decodeObject(t, first), "id")
	repeat := uploadModule(t, app, path, platform, nil, archive)
	assertStatus(t, repeat, http.StatusOK)
	if stringField(t, decodeObject(t, repeat), "id") != artifactID {
		t.Fatal("identical bytes must be stored once")
	}
	renderer := map[string]any{"kind": "renderer", "contract": "sfc-renderer:Table", "label": "Компактная таблица", "artifactId": artifactID, "entrypoint": "compact"}
	assertStatus(t, perform(t, app, http.MethodPut, "/api/v1/modules/slot-ui/resources/compact-table", renderer, platform), http.StatusCreated)
	mismatch := map[string]any{"kind": "renderer", "contract": "sfc-renderer:Tooltip", "label": "X", "artifactId": artifactID, "entrypoint": "compact"}
	assertErrorCode(t, perform(t, app, http.MethodPut, "/api/v1/modules/slot-ui/resources/mismatch", mismatch, platform), http.StatusBadRequest, "module_resource_contract_mismatch")

	asset := "/api/v1/workspace-modules/slot-ui/artifacts/" + artifactID + "/assets/module.js"
	assertStatus(t, perform(t, app, http.MethodGet, asset, nil, fixture.viewer), http.StatusNotFound) // used by a resource, but the module is not connected
	publish := cloneHeaders(platform)
	publish["If-Match"] = currentModuleETagFor(t, app, platform, "slot-ui")
	assertStatus(t, perform(t, app, http.MethodPost, "/api/v1/modules/slot-ui/commits", map[string]any{"message": "Table"}, publish), http.StatusCreated)
	assertStatus(t, perform(t, app, http.MethodGet, asset, nil, fixture.viewer), http.StatusNotFound) // committed, still not connected
	connect(t, app, fixture.workspaceAdmin, "slot-ui")
	served := perform(t, app, http.MethodGet, asset, nil, fixture.viewer)
	assertStatus(t, served, http.StatusOK)
	if served.Header.Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatal("module.js content type")
	}
	live := liveDomain(t, app, fixture.viewer, "")
	resources := live.body["modules"].([]any)[0].(map[string]any)["resources"].([]any)
	if len(resources) != 1 || resources[0].(map[string]any)["reference"] != "slot-ui:compact-table" {
		t.Fatalf("published renderer resource expected: %v", resources)
	}
	if !strings.HasSuffix(resources[0].(map[string]any)["artifact"].(map[string]any)["js"].(string), "/assets/module.js") {
		t.Fatal("subscriber asset address expected")
	}
}

type liveResult struct {
	response *http.Response
	body     map[string]any
}

func liveDomain(t *testing.T, app *fiber.App, headers map[string]string, etag string) liveResult {
	t.Helper()
	request := cloneHeaders(headers)
	if etag != "" {
		request["If-None-Match"] = etag
	}
	response := perform(t, app, http.MethodGet, "/api/v1/domain", nil, request)
	result := liveResult{response: response}
	if response.StatusCode == http.StatusOK {
		raw, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &result.body); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func workspaceRevision(t *testing.T, app *fiber.App, headers map[string]string) int {
	t.Helper()
	body := liveDomain(t, app, headers, "").body
	return int(body["workspace"].(map[string]any)["state"].(map[string]any)["revision"].(float64))
}

func headSequence(t *testing.T, app *fiber.App, headers map[string]string) int64 {
	t.Helper()
	body := liveDomain(t, app, headers, "").body
	return int64(body["workspace"].(map[string]any)["state"].(map[string]any)["headSequence"].(float64))
}

func connect(t *testing.T, app *fiber.App, headers map[string]string, module string) {
	t.Helper()
	request := cloneHeaders(headers)
	request["If-Match"] = fmt.Sprintf(`"%d"`, workspaceRevision(t, app, headers))
	assertStatus(t, perform(t, app, http.MethodPut, "/api/v1/workspace-modules/"+module, nil, request), http.StatusOK)
}

func disconnect(t *testing.T, app *fiber.App, headers map[string]string, module string) {
	t.Helper()
	request := cloneHeaders(headers)
	request["If-Match"] = fmt.Sprintf(`"%d"`, workspaceRevision(t, app, headers))
	assertStatus(t, perform(t, app, http.MethodDelete, "/api/v1/workspace-modules/"+module, nil, request), http.StatusOK)
}

func currentModuleETag(t *testing.T, app *fiber.App, headers map[string]string) string {
	return currentModuleETagFor(t, app, headers, "vocabs-service")
}

func currentModuleETagFor(t *testing.T, app *fiber.App, headers map[string]string, module string) string {
	t.Helper()
	response := perform(t, app, http.MethodGet, "/api/v1/modules/"+module+"/state", nil, headers)
	assertStatus(t, response, http.StatusOK)
	return response.Header.Get("ETag")
}

func changeSequence(t *testing.T, app *fiber.App, headers map[string]string, base string) int {
	t.Helper()
	return numberField(t, decodeObject(t, perform(t, app, http.MethodGet, base+"/state", nil, headers)), "changeSequence")
}

func artifactZIP(t *testing.T, identity string) []byte {
	t.Helper()
	return zipFiles(t, map[string]string{
		"manifest.json": fmt.Sprintf(`{"identity":%q,"formatVersion":3,"hostApi":1,"exports":[{"id":"compact-table","kind":"renderer","contract":"sfc-renderer:Table","entrypoint":"compact"}]}`, identity),
		"module.js":     "export default () => ({})",
		"module.css":    ".compact{color:#297bba}",
	})
}

func zipFiles(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var payload bytes.Buffer
	writer := zip.NewWriter(&payload)
	for name, source := range files {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, source); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return payload.Bytes()
}
