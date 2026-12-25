//go:build e2e

package e2e_test

import (
	"net/http"
	"testing"
)

func TestModuleIdentityChange(t *testing.T) {
	f := newServiceAPIFixture(t)
	headers := cloneHeaders(f.platform)
	delete(headers, "X-Endge-Workspace")
	const root = "/api/v1/modules/"
	create := func(identity string) string {
		t.Helper()
		r := perform(t, f.app, "POST", "/api/v1/modules", moduleArgs{"identity": identity, "name": "Old name"}, headers)
		assertStatus(t, r, http.StatusCreated)
		return stringField(t, decodeObject(t, r), "id")
	}
	patch := func(identity, rev string, body moduleArgs) *http.Response {
		t.Helper()
		h := cloneHeaders(headers)
		h["If-Match"] = rev
		return perform(t, f.app, "PATCH", root+identity, body, h)
	}
	id := create("vocabs-service")
	create("taken")
	doc := moduleArgs{"identity": "Airport", "displayName": "Airport", "source": "defineType({ fields: { code: field('String') } })", "sourceVersion": 1, "exported": true}
	assertStatus(t, perform(t, f.app, "POST", root+"vocabs-service/documents/types", doc, headers), 201)
	for _, bad := range []string{"", "Mixed-Case", "bad--id", "invalid id"} {
		assertErrorCode(t, patch("vocabs-service", `"1"`, moduleArgs{"newIdentity": bad}), 400, "module_metadata_invalid")
	}
	denied := cloneHeaders(f.viewer)
	delete(denied, "X-Endge-Workspace")
	denied["If-Match"] = `"1"`
	change := moduleArgs{"newIdentity": "directory", "name": "Справочники"}
	assertStatus(t, perform(t, f.app, "PATCH", root+"vocabs-service", change, denied), 403)
	assertStatus(t, perform(t, f.app, "PATCH", root+"vocabs-service", change, headers), 428)
	assertErrorCode(t, patch("vocabs-service", `"9"`, change), 409, "module_conflict")
	assertErrorCode(t, patch("vocabs-service", `"1"`, moduleArgs{"newIdentity": "taken", "name": "Do not save"}), 409, "module_identity_blocked")
	saved := patch("vocabs-service", `"1"`, change)
	assertStatus(t, saved, 200)
	card := decodeObject(t, saved)
	if card["name"] != "Справочники" || card["id"] != id || card["identity"] != "directory" || saved.Header.Get("ETag") != `"2"` {
		t.Fatalf("renamed card: %v", card)
	}
	assertStatus(t, perform(t, f.app, "GET", root+"vocabs-service", nil, headers), 404)
	state := decodeObject(t, perform(t, f.app, "GET", root+"directory/state", nil, headers))
	if len(state["documents"].([]any)) != 1 || numberField(t, state, "changeSequence") != 1 {
		t.Fatal("lost content")
	}
	connect(t, f.app, f.workspaceAdmin, "directory")
	assertErrorCode(t, patch("directory", `"2"`, moduleArgs{"newIdentity": "moved", "name": "Bad"}), 409, "module_identity_blocked")
	assertStatus(t, patch("directory", `"2"`, moduleArgs{"name": "Display only"}), 200)
	assertStatus(t, perform(t, f.app, "POST", "/api/v1/commits", moduleArgs{"message": "With module", "expectedHeadSequence": headSequence(t, f.app, f.workspaceAdmin)}, f.workspaceAdmin), 201)
	disconnect(t, f.app, f.workspaceAdmin, "directory")
	blocked := patch("directory", `"3"`, moduleArgs{"newIdentity": "moved"})
	assertStatus(t, blocked, 409)
	if objectField(t, decodeObject(t, blocked), "details")["reason"] != "history" {
		t.Fatal("missing history blocker")
	}
	create("unlinked")
	doc["source"] = "defineComposition({ runtimes: { list: query('unlinked:airports'), other: query(\"missing:airports\") } })"
	doc["identity"] = "sample"
	delete(doc, "exported")
	assertStatus(t, perform(t, f.app, "POST", "/api/v1/compositions", doc, f.platform), 201)
	assertErrorCode(t, patch("unlinked", `"1"`, moduleArgs{"newIdentity": "free"}), 409, "module_identity_blocked")
	create("other")
	assertErrorCode(t, patch("other", `"1"`, moduleArgs{"newIdentity": "missing"}), 409, "module_identity_blocked")
	assertStatus(t, uploadModule(t, f.app, "/api/v1/modules", headers, map[string]string{"name": "Slot"}, moduleZIP(t, "1.0.0", "export default {}")), 201)
	assertErrorCode(t, patch("slot-ui", `"1"`, moduleArgs{"newIdentity": "renamed"}), 409, "module_identity_blocked")
}
