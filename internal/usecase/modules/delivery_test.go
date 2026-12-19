package modules

import (
	"encoding/json"
	"testing"

	"github.com/endge-lab/service-backend/internal/domain/entities"
)

func moduleDoc(kind, identity string, exported bool, data map[string]any) entities.ModuleDocument {
	raw, _ := json.Marshal(data)
	document := entities.ModuleDocument{Exported: exported}
	document.Type, document.Identity, document.Data = kind, identity, raw
	return document
}

func TestDeliveredKeysFollowsReferencesFromExports(t *testing.T) {
	docs := []entities.ModuleDocument{
		moduleDoc("compositions", "catalog", true, map[string]any{"source": "defineComposition({ runtimes: { list: query('vocabs:airports') } })"}),
		moduleDoc("queries", "airports", false, map[string]any{"source": "defineQuery({ result: type('Airport') })"}),
		moduleDoc("types", "Airport", false, map[string]any{"source": "defineType({ code: field('String') })"}),
		moduleDoc("updates", "fill", false, map[string]any{"storeIdentity": "directory"}),
		moduleDoc("stores", "directory", false, map[string]any{"source": "defineStore({})"}),
		moduleDoc("types", "Secret", false, map[string]any{"source": "defineType({})"}),
	}
	delivered := deliveredKeys("vocabs", docs)
	for _, key := range []string{"compositions:catalog", "queries:airports", "types:Airport"} {
		if !delivered[key] {
			t.Fatalf("%s must be delivered: %v", key, delivered)
		}
	}
	for _, key := range []string{"types:Secret", "updates:fill", "stores:directory"} {
		if delivered[key] {
			t.Fatalf("%s is not reachable from exports: %v", key, delivered)
		}
	}
}

func TestDeliveredKeysPlainFieldReference(t *testing.T) {
	docs := []entities.ModuleDocument{
		moduleDoc("updates", "fill", true, map[string]any{"storeIdentity": "directory"}),
		moduleDoc("stores", "directory", false, map[string]any{}),
	}
	if delivered := deliveredKeys("m", docs); !delivered["stores:directory"] {
		t.Fatalf("store referenced by a plain field must be delivered: %v", delivered)
	}
}

func TestDeliveredKeysIgnoresIncidentalNamesAndOtherCollections(t *testing.T) {
	docs := []entities.ModuleDocument{
		moduleDoc("compositions", "catalog", true, map[string]any{
			"description": "Private",
			"source":      "defineComposition({ description: \"query('Private')\", runtimes: { item: query('catalog-source') } })\n// query('Private')",
		}),
		moduleDoc("queries", "catalog-source", false, map[string]any{"source": "type(Airport)"}),
		moduleDoc("types", "Airport", false, map[string]any{}),
		moduleDoc("types", "catalog-source", false, map[string]any{}),
		moduleDoc("queries", "Private", false, map[string]any{}),
	}
	delivered := deliveredKeys("m", docs)
	if !delivered["queries:catalog-source"] || !delivered["types:Airport"] {
		t.Fatalf("typed dependencies must be delivered: %v", delivered)
	}
	if delivered["types:catalog-source"] || delivered["queries:Private"] {
		t.Fatalf("incidental matches must not be delivered: %v", delivered)
	}
}
