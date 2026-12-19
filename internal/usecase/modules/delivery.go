package modules

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
)

// Skip comments and unrelated strings before matching a call's literal argument.
var sourceReference = regexp.MustCompile("(?s:/\\*.*?\\*/)|//[^\\r\\n]*|\\b([A-Za-z][A-Za-z0-9]*)\\s*\\(\\s*(?:'([A-Za-z0-9_.:-]+)'|\"([A-Za-z0-9_.:-]+)\"|([A-Za-z_$][A-Za-z0-9_$]*))\\s*[,)]|'(?:\\\\.|[^'\\\\])*'|\"(?:\\\\.|[^\"\\\\])*\"|`(?:\\\\.|[^`\\\\])*`")

var referenceCollection = map[string]string{
	"type": "types", "field": "types",
	"component": "components", "composition": "compositions",
	"filter": "filters", "filterView": "filters", "i18n": "i18n-bundles",
	"mock": "mocks", "query": "queries", "stream": "streams", "store": "stores",
	"style": "styles", "converter": "converters", "convert": "converters",
	"dataView": "data-views", "computation": "computations",
}

var referenceFieldCollection = map[string]string{
	"storeIdentity": "stores", "queryIdentity": "queries", "typeIdentity": "types",
	"componentIdentity": "components", "compositionIdentity": "compositions",
}

// deliveredKeys returns type:identity keys of the module documents that reach
// subscribed workspaces: every export and each internal document an export
// references, transitively. Collection names disambiguate equal identities
// and arbitrary content such as labels must never expand the delivery graph.
func deliveredKeys(moduleIdentity string, docs []entities.ModuleDocument) map[string]bool {
	byKey := make(map[string]int, len(docs))
	for index, document := range docs {
		byKey[document.Type+":"+document.Identity] = index
	}
	delivered := map[string]bool{}
	pending := []int{}
	for index, document := range docs {
		if document.Exported {
			delivered[document.Type+":"+document.Identity] = true
			pending = append(pending, index)
		}
	}
	for len(pending) > 0 {
		document := docs[pending[len(pending)-1]]
		pending = pending[:len(pending)-1]
		for _, key := range documentReferenceKeys(moduleIdentity, document) {
			if target, exists := byKey[key]; exists && !delivered[key] {
				delivered[key] = true
				pending = append(pending, target)
			}
		}
	}
	return delivered
}

func documentReferenceKeys(moduleIdentity string, document entities.ModuleDocument) []string {
	var data map[string]any
	if json.Unmarshal(document.Data, &data) != nil {
		return nil
	}
	result := []string{}
	add := func(collection, identity string) {
		if identity == "" || collection == "" {
			return
		}
		owner, target, qualified := strings.Cut(identity, ":")
		if qualified {
			if owner != moduleIdentity {
				return
			}
			identity = target
		}
		result = append(result, collection+":"+identity)
	}
	for field, collection := range referenceFieldCollection {
		identity, _ := data[field].(string)
		add(collection, identity)
	}
	source, _ := data["source"].(string)
	for _, match := range sourceReference.FindAllStringSubmatch(source, -1) {
		call := match[1]
		identity := match[2] + match[3]
		if identity == "" && (call == "field" || call == "type") {
			identity = match[4]
		}
		add(referenceCollection[call], identity)
	}
	return result
}
