package modules

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
)

// qualifiedReferencePattern recognizes the canonical saved form of a module
// reference in Source: <call>('<module>:<entity>'). It matches the same calls the
// compiler resolves; it reads saved references and never rewrites them.
var qualifiedReferencePattern = regexp.MustCompile(`\b(type|query|composition|component|store|filter|computation|converter|style|i18n|mock|dataView|stream|resource)\(\s*['"]([a-z0-9]+(?:-[a-z0-9]+)*):([^'"\s:]+)['"]\s*\)`)

// UsageQuery filters the usage report. Workspace and Target are optional.
type UsageQuery struct {
	Workspace string
	Target    string
	Limit     int
	Offset    int
}

// UsagePage is the paginated usage report of one module.
type UsagePage struct {
	Items []entities.ModuleUsageWorkspace `json:"items"`
	Total int                             `json:"total"`
}

// Usage reports saved references to a module per visible workspace. It only
// inspects workspaces the caller may read; workspaces without access are not
// counted and their existence is not disclosed. A connection without references
// is reported with an empty reference list; it is not a usage.
func (c *Content) Usage(ctx context.Context, identity string, query UsageQuery) (UsagePage, error) {
	current, err := shared.Actor(ctx)
	if err != nil {
		return UsagePage{}, err
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return UsagePage{}, contentError(err)
	}
	_, viaToken := entities.AccessTokenFromContext(ctx)
	platform := current.PlatformAdmin && !viaToken
	if token, ok := entities.AccessTokenFromContext(ctx); ok && token.WorkspaceIdentity != "" {
		// A workspace-scoped token sees only its own workspace.
		query.Workspace = token.WorkspaceIdentity
	}
	workspaces, err := c.content.ListUsageWorkspaces(ctx, current.User.ID, platform)
	if err != nil {
		return UsagePage{}, err
	}
	linked, err := c.content.ModuleLinkedWorkspaceIDs(ctx, module.ID)
	if err != nil {
		return UsagePage{}, err
	}
	items := []entities.ModuleUsageWorkspace{}
	for _, workspace := range workspaces {
		if query.Workspace != "" && workspace.Identity != query.Workspace {
			continue
		}
		references, scanErr := c.workspaceReferences(ctx, workspace.ID, module.Identity, query.Target)
		if scanErr != nil {
			return UsagePage{}, scanErr
		}
		if !linked[workspace.ID] && len(references) == 0 {
			continue
		}
		items = append(items, entities.ModuleUsageWorkspace{Workspace: workspace.Identity, Name: workspace.DisplayName, Connected: linked[workspace.ID], References: references})
	}
	total := len(items)
	if query.Limit <= 0 || query.Limit > 200 {
		query.Limit = 50
	}
	if query.Offset >= total {
		return UsagePage{Items: []entities.ModuleUsageWorkspace{}, Total: total}, nil
	}
	end := min(total, query.Offset+query.Limit)
	return UsagePage{Items: items[query.Offset:end], Total: total}, nil
}

// WorkspaceUsage returns references to a module in the current workspace only.
func (c *Content) WorkspaceUsage(ctx context.Context, identity string) ([]entities.ModuleUsageReference, error) {
	if _, err := shared.Actor(ctx); err != nil {
		return nil, err
	}
	scope, err := shared.Access(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = c.catalog.GetModule(ctx, identity); err != nil {
		return nil, contentError(err)
	}
	return c.workspaceReferences(ctx, scope.Workspace.ID, identity, "")
}

func (c *Content) workspaceReferences(ctx context.Context, workspaceID, moduleIdentity, target string) ([]entities.ModuleUsageReference, error) {
	result := []entities.ModuleUsageReference{}
	for _, kind := range entities.DocumentCollections {
		if kind == entities.CollectionFolders {
			continue
		}
		values, err := c.documents.ListAllDocuments(ctx, workspaceID, kind, false)
		if err != nil {
			return nil, err
		}
		for _, document := range values {
			for _, reference := range ExtractReferences(string(document.Data), moduleIdentity) {
				if target != "" && reference.Target != target {
					continue
				}
				reference.Source, reference.DocumentType, reference.Identity, reference.DisplayName = "document", kind, document.Identity, document.DisplayName
				result = append(result, reference)
			}
		}
	}
	workspace, err := c.content.GetWorkspaceRecord(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for _, reference := range ConfigurationReferences(workspace.Configuration, moduleIdentity) {
		if target != "" && reference.Target != target {
			continue
		}
		result = append(result, reference)
	}
	return result, nil
}

// ExtractReferences finds module-qualified references in a document payload.
// contextSwitch branches are reported with Conditional=true.
func ExtractReferences(payload, moduleIdentity string) []entities.ModuleUsageReference {
	var data map[string]any
	if json.Unmarshal([]byte(payload), &data) != nil {
		return nil
	}
	source, _ := data["source"].(string)
	if source == "" {
		return nil
	}
	result := []entities.ModuleUsageReference{}
	seen := map[string]bool{}
	for _, match := range qualifiedReferencePattern.FindAllStringSubmatchIndex(source, -1) {
		call := source[match[2]:match[3]]
		module := source[match[4]:match[5]]
		entity := source[match[6]:match[7]]
		if module != moduleIdentity {
			continue
		}
		conditional := insideContextSwitch(source[:match[0]])
		key := call + ":" + entity + map[bool]string{true: "?", false: ""}[conditional]
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, entities.ModuleUsageReference{Target: module + ":" + entity, Call: call, Conditional: conditional})
	}
	return result
}

// insideContextSwitch reports whether an unclosed contextSwitch( call precedes the position.
func insideContextSwitch(prefix string) bool {
	index := strings.LastIndex(prefix, "contextSwitch(")
	if index < 0 {
		return false
	}
	depth := 0
	for _, char := range prefix[index+len("contextSwitch"):] {
		switch char {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	return depth > 0
}

// ConfigurationReferences finds stable resource references in workspace UI settings:
// defaultRenderers.<Tag>.resource and timelinePresets[].resource.
func ConfigurationReferences(raw json.RawMessage, moduleIdentity string) []entities.ModuleUsageReference {
	var configuration map[string]any
	if json.Unmarshal(raw, &configuration) != nil {
		return nil
	}
	result := []entities.ModuleUsageReference{}
	add := func(path, value string) {
		if strings.HasPrefix(value, moduleIdentity+":") {
			result = append(result, entities.ModuleUsageReference{Source: "configuration", Path: path, Target: value, Call: "resource"})
		}
	}
	if renderers, ok := configuration["defaultRenderers"].(map[string]any); ok {
		tags := make([]string, 0, len(renderers))
		for tag := range renderers {
			tags = append(tags, tag)
		}
		sort.Strings(tags)
		for _, tag := range tags {
			if item, ok := renderers[tag].(map[string]any); ok {
				value, _ := item["resource"].(string)
				add("defaultRenderers."+tag, value)
			}
		}
	}
	if presets, ok := configuration["timelinePresets"].([]any); ok {
		for _, entry := range presets {
			if item, ok := entry.(map[string]any); ok {
				value, _ := item["resource"].(string)
				add("timelinePresets", value)
			}
		}
	}
	if value, ok := configuration["defaultTimelinePreset"].(string); ok {
		add("defaultTimelinePreset", value)
	}
	return result
}
