//go:build e2e

package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

type moduleArgs = map[string]any

func TestModuleMCP(t *testing.T) {
	f := newServiceAPIFixture(t)
	token := func(owner map[string]string, scope string, all, commit, remove bool) map[string]string {
		body := moduleArgs{"scope": scope, "allWorkspaces": all, "commit": commit, "delete": remove, "name": uuid.NewString(), "expiresAt": time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}
		if !all {
			body["workspaceIdentity"] = f.workspace
		}
		secret, _ := createAccessToken(t, f.app, owner, body, scope)
		return bearer(secret)
	}
	full := token(f.platform, "write", true, true, true)
	read := token(f.platform, "read", true, false, false)
	write := token(f.platform, "write", true, false, false)
	single := token(f.platform, "write", false, true, true)
	localAdmin := token(f.workspaceAdmin, "write", true, true, true)
	rpc := func(h map[string]string, method string, params moduleArgs) moduleArgs {
		t.Helper()
		headers := cloneHeaders(h)
		headers["Accept"] = "application/json, text/event-stream"
		r := perform(t, f.app, "POST", "/mcp", moduleArgs{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, headers)
		assertStatus(t, r, 200)
		return decodeObject(t, r)
	}
	call := func(h map[string]string, tool string, args moduleArgs, fail bool) moduleArgs {
		t.Helper()
		res := rpc(h, "tools/call", moduleArgs{"name": "endge_" + tool, "arguments": args})
		if res["error"] != nil {
			if fail {
				return nil
			}
			t.Fatalf("%s RPC error: %v", tool, res["error"])
		}
		out := objectField(t, res, "result")
		if (out["isError"] == true) != fail {
			t.Fatalf("%s unexpected result: %v", tool, out)
		}
		var v moduleArgs
		if err := json.Unmarshal([]byte(out["content"].([]any)[0].(moduleArgs)["text"].(string)), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	mod := moduleArgs{"identity": "airports"}
	for _, c := range []struct {
		h                                      map[string]string
		state, create, commit, remove, restore bool
	}{{full, true, true, true, true, true}, {single, false, false, false, false, false}, {read, true, false, false, false, false}, {localAdmin, false, false, false, false, false}, {write, true, true, false, false, false}, {token(f.platform, "write", true, true, false), true, true, true, false, false}, {token(f.platform, "write", true, false, true), true, true, false, true, false}, {f.platform, true, true, true, true, true}, {full, true, true, true, true, true}} {
		list := objectField(t, rpc(c.h, "tools/list", moduleArgs{}), "result")
		names := map[string]bool{}
		for _, tool := range list["tools"].([]any) {
			names[tool.(moduleArgs)["name"].(string)] = true
		}
		for name, want := range map[string]bool{"list_modules": true, "get_module_state": c.state, "create_module": c.create, "upload_module_artifact": c.create, "commit_module": c.commit, "delete_module_document": c.remove, "restore_module_commit": c.restore, "transfer_to_module": c.restore} {
			if names["endge_"+name] != want {
				t.Fatalf("%s availability, want %v", name, want)
			}
		}
	}
	for want, headers := range map[string]map[string]string{"catalog": single, "read": read, "write": write} {
		if value := call(headers, "status", moduleArgs{}, false)["moduleAccess"]; value != want {
			t.Fatalf("moduleAccess=%v want %s", value, want)
		}
	}
	call(write, "create_module", moduleArgs{"identity": "temporary", "name": "Test"}, false)
	rename := moduleArgs{"identity": "temporary", "revision": 1, "newIdentity": "renamed"}
	call(read, "update_module", rename, true)
	call(single, "update_module", rename, true)
	if call(write, "update_module", rename, false)["identity"] != "renamed" {
		t.Fatal("missing MCP rename")
	}
	create := moduleArgs{"identity": "airports", "name": "Airports"}
	call(read, "create_module", create, true)
	call(write, "create_module", create, false)
	call(single, "get_module_state", mod, true)
	call(localAdmin, "get_module_state", mod, true)
	assertErrorCode(t, perform(t, f.app, "GET", "/api/v1/modules/airports/state", nil, full), 403, "access_token_route_forbidden")
	run := func(tool string, args moduleArgs) moduleArgs {
		t.Helper()
		args["identity"] = "airports"
		return call(full, tool, args, false)
	}
	state := func() moduleArgs { return call(read, "get_module_state", mod, false) }
	run("update_module", moduleArgs{"revision": 1, "name": "Airport directory"})
	run("save_module_folder", moduleArgs{"folderIdentity": "data", "displayName": "Data", "revision": 0})
	source := "defineType({ fields: { code: field('String') } })"
	run("create_module_document", moduleArgs{"collection": "types", "data": moduleArgs{"identity": "Airport", "displayName": "Airport", "folderIdentity": "data", "source": source, "sourceVersion": 1}})
	doc := moduleArgs{"identity": "airports", "collection": "types", "document": "Airport"}
	if objectField(t, call(read, "get_module_document", doc, false), "data")["source"] != source {
		t.Fatal("missing private source")
	}
	if call(read, "list_module_documents", mod, false)["total"] != float64(1) {
		t.Fatal("expected one document")
	}
	patch := moduleArgs{"identity": "airports", "collection": "types", "document": "Airport", "revision": 1, "changes": moduleArgs{"deleted": true}}
	call(write, "update_module_document", patch, true)
	patch["changes"] = moduleArgs{"exported": true}
	call(write, "update_module_document", patch, false)
	if call(write, "update_module_document", patch, true)["status"] != float64(409) {
		t.Fatal("stale revision accepted")
	}
	run("module_document_history", doc)
	art := run("upload_module_artifact", moduleArgs{"archiveBase64": base64.StdEncoding.EncodeToString(artifactZIP(t, "airports"))})
	if call(full, "update_module", moduleArgs{"identity": "airports", "newIdentity": "moved", "revision": state()["module"].(moduleArgs)["revision"]}, true)["status"] != float64(409) {
		t.Fatal("artifact did not block rename")
	}
	run("get_module_artifact_asset", moduleArgs{"artifactId": art["id"], "file": "module.js"})
	run("save_module_resource", moduleArgs{"revision": 0, "export": "compact-table", "kind": "renderer", "label": "Compact", "contract": "sfc-renderer:Table", "artifactId": art["id"], "entrypoint": "compact"})
	seq := state()["changeSequence"]
	commit := run("commit_module", moduleArgs{"expectedChangeSequence": seq, "message": "First"})
	run("list_module_commits", mod)
	run("module_commit_diff", moduleArgs{"commitId": commit["id"]})
	revs := run("list_module_revisions", moduleArgs{"kind": "document"})
	rev := revs["items"].([]any)[0].(moduleArgs)
	snapshot := run("get_module_revision", moduleArgs{"revisionId": rev["id"]})
	if snapshot["accessTokenId"] == nil || commit["accessTokenId"] == nil || rev["accessTokenName"] == nil {
		t.Fatal("missing agent attribution")
	}
	run("delete_module_document", moduleArgs{"collection": "types", "document": "Airport", "revision": 2})
	run("restore_module_revision", moduleArgs{"revisionId": rev["id"], "expectedChangeSequence": state()["changeSequence"]})
	run("delete_module_resource", moduleArgs{"export": "compact-table", "revision": 1})
	run("restore_module_commit", moduleArgs{"commitId": commit["id"], "expectedChangeSequence": state()["changeSequence"]})
	link := func(tool string) {
		t.Helper()
		run(tool, moduleArgs{"workspace": f.workspace, "revision": workspaceRevision(t, f.app, f.platform)})
	}
	link("connect_workspace_module")
	link("connect_workspace_module")
	link("disconnect_workspace_module")
	link("disconnect_workspace_module")
	assertStatus(t, perform(t, f.app, "POST", "/api/v1/types", moduleArgs{"identity": "Station", "displayName": "Station", "source": source, "sourceVersion": 1}, f.platform), 201)
	plan := moduleArgs{"workspace": f.workspace, "plan": moduleArgs{"requestId": uuid.NewString(), "expectedChangeSequence": state()["changeSequence"], "message": "Move", "documents": []moduleArgs{{"type": "types", "identity": "Station", "revision": 1, "exported": true}}, "rewrites": []moduleArgs{}}}
	plan["plan"].(moduleArgs)["rewrites"] = []moduleArgs{{"type": "auth-profiles", "identity": "private", "revision": 1, "source": "x"}}
	plan["identity"] = "airports"
	if call(full, "plan_module_transfer", plan, true)["status"] != float64(403) {
		t.Fatal("transfer must not touch auth-profiles")
	}
	plan["plan"].(moduleArgs)["rewrites"] = []moduleArgs{}
	run("plan_module_transfer", plan)
	assertStatus(t, perform(t, f.app, "GET", "/api/v1/types/Station", nil, f.platform), 200)
	run("transfer_to_module", plan)
	run("transfer_to_module", plan)
	run("archive_module", moduleArgs{"revision": state()["module"].(moduleArgs)["revision"]})
	call(write, "create_module", create, true)
	call(read, "list_module_archive", moduleArgs{}, false)
	run("restore_module", moduleArgs{"revision": state()["module"].(moduleArgs)["revision"]})
}
