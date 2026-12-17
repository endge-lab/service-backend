package mcp

import (
	"slices"
	"strings"
	"testing"
)

func TestMCPMovesDocumentsInOneCall(t *testing.T) {
	h := newHarness(t)
	if slices.Contains(toolNames(t, h.connect(t, "read")), "endge_move_documents") {
		t.Fatal("read token must not see endge_move_documents")
	}
	session := h.connect(t, "write")
	item := func(collection, identity string, revision int) map[string]any {
		return map[string]any{"collection": collection, "identity": identity, "revision": revision}
	}
	move := func(items ...map[string]any) (map[string]any, bool) {
		return call(t, session, "endge_move_documents", map[string]any{"folderIdentity": "vocabs", "documents": items})
	}

	moved, isError := move(item("types", "Airport", 1), item("types", "Flight", 1))
	if isError || moved["moved"] != float64(2) {
		t.Fatalf("move: %v", moved)
	}
	first := moved["documents"].([]any)[0].(map[string]any)
	if first["identity"] != "Airport" || first["revision"] != float64(2) {
		t.Fatalf("move must return new revisions: %v", moved)
	}
	if len(h.moves.calls) != 1 || h.moves.calls[0].Placement != "frontend" || h.moves.calls[0].FolderIdentity != "vocabs" || h.moves.calls[0].Documents[1].Identity != "Flight" {
		t.Fatalf("move must be one use case call: %+v", h.moves.calls)
	}

	conflict, isError := move(item("types", "Airport", 5))
	if !isError || conflict["error"] != "revision_conflict" {
		t.Fatalf("stale revision must be a revision_conflict: %v", conflict)
	}

	// Схема отклоняет эти тела до вызова use case.
	calls := len(h.moves.calls)
	for _, collection := range []string{"folders", "facets", "facet-documents", "auth-profiles"} {
		if result, rejected := move(item(collection, "x", 1)); !rejected {
			t.Fatalf("%s must be rejected: %v", collection, result)
		}
	}
	if result, rejected := move(); !rejected {
		t.Fatalf("empty list must be rejected: %v", result)
	}
	if result, rejected := move(item("types", strings.Repeat("a", 161), 1)); !rejected || result["error"] != "validation_error" {
		t.Fatalf("oversized identity must be rejected by the REST DTO: %v", result)
	}
	if len(h.moves.calls) != calls {
		t.Fatalf("invalid input must not reach the use case: %+v", h.moves.calls)
	}
}
