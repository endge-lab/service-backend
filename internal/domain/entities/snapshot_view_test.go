package entities

import (
	"encoding/json"
	"testing"
)

// TestApplicationSnapshotDefersOnlyMockContent проверяет, что меняется только содержимое Mock.
func TestApplicationSnapshotDefersOnlyMockContent(t *testing.T) {
	raw := json.RawMessage(`{"kind":"workspace-snapshot","documents":{
		"queries":[{"identity":"q","source":"query {}","big":9007199254740993}],
		"mocks":[
			{"identity":"document","contentSource":"document","source":"[1]"},
			{"identity":"code","contentSource":"code-provider","source":"{}","codeRef":"@app:rows"}
		]}}`)

	result, err := ApplicationSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Kind      string                      `json:"kind"`
		Documents map[string][]map[string]any `json:"documents"`
	}
	if err := json.Unmarshal(result, &snapshot); err != nil {
		t.Fatal(err)
	}
	mocks := snapshot.Documents[CollectionMocks]
	if snapshot.Kind != "workspace-snapshot" || len(mocks) != 2 {
		t.Fatalf("unexpected snapshot: %s", result)
	}
	if _, found := mocks[0]["source"]; found || mocks[0]["contentDeferred"] != true {
		t.Fatalf("document mock must be deferred: %v", mocks[0])
	}
	if mocks[1]["source"] != "{}" || mocks[1]["contentDeferred"] != nil {
		t.Fatalf("code provider mock must stay intact: %v", mocks[1])
	}
	var documents struct {
		Documents map[string]json.RawMessage `json:"documents"`
	}
	if err := json.Unmarshal(result, &documents); err != nil {
		t.Fatal(err)
	}
	if got := string(documents.Documents["queries"]); got != `[{"identity":"q","source":"query {}","big":9007199254740993}]` {
		t.Fatalf("queries changed: %s", got)
	}
}

// TestApplicationSnapshotRejectsInvalidDocuments проверяет, что повреждённый snapshot не отдаётся молча.
func TestApplicationSnapshotRejectsInvalidDocuments(t *testing.T) {
	for _, raw := range []string{`[]`, `{"documents":[]}`, `{"documents":{"mocks":{}}}`} {
		if _, err := ApplicationSnapshot(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected an error for %s", raw)
		}
	}
}
