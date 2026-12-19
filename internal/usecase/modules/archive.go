package modules

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
)

const MaxArchiveSize = 15 << 20
const maxExpandedSize = 32 << 20
const maxManifestSize = 16 << 10
const maxTimelinePresetsSize = 2 << 20

var identityPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var rendererPrimitivePattern = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,63}$`)
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

func validIdentity(identity string) bool {
	return len(identity) <= 128 && identityPattern.MatchString(identity)
}

func validVersion(version string) bool {
	if len(version) > 128 || !versionPattern.MatchString(version) {
		return false
	}
	withoutBuild, _, _ := strings.Cut(version, "+")
	_, prerelease, _ := strings.Cut(withoutBuild, "-")
	for _, part := range strings.Split(prerelease, ".") {
		if len(part) > 1 && part[0] == '0' && strings.Trim(part, "0123456789") == "" {
			return false
		}
	}
	return true
}

func openArchive(data []byte) (map[string]*zip.File, error) {
	if len(data) == 0 || len(data) > MaxArchiveSize {
		return nil, errors.New("invalid ZIP size")
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid ZIP: %w", err)
	}
	files := make(map[string]*zip.File, 4)
	var total uint64
	for _, file := range reader.File {
		if !file.Mode().IsRegular() || (file.Name != "manifest.json" && file.Name != "module.js" && file.Name != "module.css" && file.Name != "timeline-presets.json") {
			return nil, fmt.Errorf("invalid ZIP entry %q", file.Name)
		}
		if files[file.Name] != nil || file.UncompressedSize64 > maxExpandedSize-total {
			return nil, fmt.Errorf("duplicate entry or expanded size exceeded: %q", file.Name)
		}
		total += file.UncompressedSize64
		files[file.Name] = file
	}
	if files["manifest.json"] == nil {
		return nil, errors.New("manifest.json is required")
	}
	if file := files["module.js"]; file != nil && file.UncompressedSize64 == 0 {
		return nil, errors.New("module.js must be non-empty")
	}
	if file := files["timeline-presets.json"]; file != nil && file.UncompressedSize64 > maxTimelinePresetsSize {
		return nil, errors.New("timeline-presets.json is too large")
	}
	if files["manifest.json"].UncompressedSize64 > maxManifestSize {
		return nil, errors.New("manifest.json is too large")
	}
	return files, nil
}

func parseArchive(data []byte, expectedIdentity, actor string) (entities.ModuleVersion, error) {
	files, err := openArchive(data)
	if err != nil {
		return entities.ModuleVersion{}, err
	}
	var manifest entities.ModuleManifest
	for name, file := range files {
		reader, err := file.Open()
		if err != nil {
			return entities.ModuleVersion{}, err
		}
		if name == "manifest.json" {
			decoder := json.NewDecoder(io.LimitReader(reader, maxManifestSize+1))
			decoder.DisallowUnknownFields()
			err = decoder.Decode(&manifest)
			if err == nil && decoder.Decode(new(any)) != io.EOF {
				err = errors.New("invalid manifest JSON")
			}
		} else {
			var size int64
			size, err = io.Copy(io.Discard, io.LimitReader(reader, int64(file.UncompressedSize64)+1))
			if err == nil && uint64(size) != file.UncompressedSize64 {
				err = errors.New("invalid unpacked size")
			}
		}
		reader.Close()
		if err != nil {
			return entities.ModuleVersion{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	if !validIdentity(manifest.Identity) {
		return entities.ModuleVersion{}, errors.New("manifest.json requires a valid module identity")
	}
	if expectedIdentity != "" && manifest.Identity != expectedIdentity {
		return entities.ModuleVersion{}, fmt.Errorf("archive module identity %q does not match expected identity %q", manifest.Identity, expectedIdentity)
	}
	if !validVersion(manifest.Version) {
		return entities.ModuleVersion{}, errors.New("manifest.json requires an exact SemVer version")
	}
	if manifest.HostAPI != 1 || (manifest.FormatVersion != 1 && manifest.FormatVersion != 2) {
		return entities.ModuleVersion{}, errors.New("manifest.json requires a supported formatVersion and hostApi 1")
	}
	hasCode := files["module.js"] != nil
	presetFile := files["timeline-presets.json"]
	if manifest.FormatVersion == 1 && (!hasCode || presetFile != nil || manifest.ModuleCode) {
		return entities.ModuleVersion{}, errors.New("module format 1 requires module.js and does not support declarative presets")
	}
	if manifest.FormatVersion == 2 && (presetFile == nil || hasCode != manifest.ModuleCode || (!hasCode && files["module.css"] != nil)) {
		return entities.ModuleVersion{}, errors.New("module format 2 requires timeline-presets.json and a matching moduleCode declaration")
	}
	if manifest.Contributes != nil {
		if err := validateRenderers(manifest.Contributes.Renderers); err != nil {
			return entities.ModuleVersion{}, err
		}
		if err := validateTimelinePresets(manifest.Contributes.TimelinePresets); err != nil {
			return entities.ModuleVersion{}, err
		}
	}
	if presetFile != nil {
		if err := validateTimelinePresetFile(presetFile, manifest); err != nil {
			return entities.ModuleVersion{}, fmt.Errorf("timeline-presets.json: %w", err)
		}
	}
	sum := sha256.Sum256(data)
	return entities.ModuleVersion{Version: manifest.Version, Manifest: manifest, SHA256: hex.EncodeToString(sum[:]), Size: len(data), HasCSS: files["module.css"] != nil, Archive: data, PublishedBy: actor}, nil
}

func validateRenderers(renderers []entities.ModuleRendererDescriptor) error {
	seen := make(map[string]bool, len(renderers))
	for _, renderer := range renderers {
		key := renderer.Primitive + "/" + renderer.ID
		if !rendererPrimitivePattern.MatchString(renderer.Primitive) || len(renderer.ID) > 128 || !identityPattern.MatchString(renderer.ID) ||
			strings.TrimSpace(renderer.Label) == "" || len(renderer.Label) > 640 || seen[key] {
			return fmt.Errorf("invalid or duplicate renderer descriptor %q", key)
		}
		seen[key] = true
	}
	return nil
}

var timelinePresetSettingPattern = regexp.MustCompile(`^(options|attributes|columns|grouping|groupAppearance|columnPresentation|interactionAppearance|sorting|markers|tooltips\.timing)(\.[a-zA-Z0-9_-]+)*$`)

func validateTimelinePresets(presets []entities.ModuleTimelinePresetDescriptor) error {
	seen := make(map[string]bool, len(presets))
	for _, preset := range presets {
		if strings.TrimSpace(preset.Name) == "" || len(preset.Name) > 128 ||
			len(preset.Label) > 640 || seen[preset.Name] || len(preset.Managed) > 256 {
			return fmt.Errorf("invalid or duplicate Timeline preset descriptor %q", preset.Name)
		}
		seen[preset.Name] = true
		paths := make(map[string]bool, len(preset.Managed))
		for _, path := range preset.Managed {
			if len(path) > 160 || paths[path] || !timelinePresetSettingPattern.MatchString(path) {
				return fmt.Errorf("invalid managed Timeline preset setting %q", path)
			}
			for _, key := range strings.Split(path, ".") {
				if key == "__proto__" || key == "prototype" || key == "constructor" {
					return fmt.Errorf("invalid managed Timeline preset setting %q", path)
				}
			}
			paths[path] = true
		}
	}
	return nil
}

type timelinePresetRecipe struct {
	ID                 string          `json:"id,omitempty"`
	Name               string          `json:"name,omitempty"`
	Kind               string          `json:"kind,omitempty"`
	When               string          `json:"when,omitempty"`
	Target             string          `json:"target,omitempty"`
	SelectionHighlight json.RawMessage `json:"selectionHighlight,omitempty"`
	Paused             bool            `json:"paused,omitempty"`
	Recipe             struct {
		Backdrop    map[string]json.RawMessage `json:"backdrop,omitempty"`
		Layout      map[string]json.RawMessage `json:"layout"`
		Overlays    []json.RawMessage          `json:"overlays,omitempty"`
		Elements    []json.RawMessage          `json:"elements,omitempty"`
		BasePaused  bool                       `json:"basePaused,omitempty"`
		Tooltip     json.RawMessage            `json:"tooltip,omitempty"`
		BaseTooltip json.RawMessage            `json:"baseTooltip,omitempty"`
		Variants    []json.RawMessage          `json:"variants,omitempty"`
	} `json:"recipe"`
}

type timelinePresetDefinition struct {
	Name                  string                          `json:"name"`
	Attributes            map[string]json.RawMessage      `json:"attributes,omitempty"`
	Options               map[string]json.RawMessage      `json:"options,omitempty"`
	Columns               []map[string]json.RawMessage    `json:"columns,omitempty"`
	ColumnPresentation    map[string]json.RawMessage      `json:"columnPresentation,omitempty"`
	Markers               map[string]json.RawMessage      `json:"markers,omitempty"`
	Sorting               map[string]json.RawMessage      `json:"sorting,omitempty"`
	Grouping              map[string]json.RawMessage      `json:"grouping,omitempty"`
	GroupAppearance       map[string]json.RawMessage      `json:"groupAppearance,omitempty"`
	InteractionAppearance map[string]json.RawMessage      `json:"interactionAppearance,omitempty"`
	Tooltips              map[string]json.RawMessage      `json:"tooltips,omitempty"`
	Recipes               []timelinePresetRecipe          `json:"recipes,omitempty"`
	Profiles              map[string]timelinePresetRecipe `json:"profiles,omitempty"`
}

// validateDeclarativePreset checks one declarative TimelineChart preset (format 2
// definition) stored as a module resource. Profiles require code and are rejected.
func validateDeclarativePreset(raw json.RawMessage) error {
	if len(raw) > maxTimelinePresetsSize {
		return errors.New("preset definition is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var item timelinePresetDefinition
	if err := decoder.Decode(&item); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF || strings.TrimSpace(item.Name) == "" || len(item.Name) > 128 || len(item.Profiles) > 0 {
		return errors.New("a declarative preset needs a name and no code profiles")
	}
	seen := make(map[string]bool, len(item.Recipes))
	for _, recipe := range item.Recipes {
		if strings.TrimSpace(recipe.ID) == "" || seen[recipe.ID] || len(recipe.Recipe.Layout) == 0 {
			return fmt.Errorf("invalid or duplicate recipe %q", recipe.ID)
		}
		seen[recipe.ID] = true
	}
	return nil
}

func validateTimelinePresetFile(file *zip.File, manifest entities.ModuleManifest) error {
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	var definitions []timelinePresetDefinition
	decoder := json.NewDecoder(io.LimitReader(reader, maxTimelinePresetsSize+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&definitions); err != nil {
		return err
	}
	if len(definitions) == 0 || decoder.Decode(new(any)) != io.EOF || manifest.Contributes == nil {
		return errors.New("expected a non-empty list of declared presets")
	}
	declared := make(map[string]bool)
	for _, preset := range manifest.Contributes.TimelinePresets {
		declared[preset.Name] = true
	}
	for _, item := range definitions {
		if !declared[item.Name] || (!manifest.ModuleCode && len(item.Profiles) > 0) {
			return fmt.Errorf("invalid preset definition %q", item.Name)
		}
		delete(declared, item.Name)
		seen := make(map[string]bool, len(item.Recipes))
		for _, recipe := range item.Recipes {
			if strings.TrimSpace(recipe.ID) == "" || seen[recipe.ID] || len(recipe.Recipe.Layout) == 0 {
				return fmt.Errorf("invalid or duplicate recipe %q in preset %q", recipe.ID, item.Name)
			}
			seen[recipe.ID] = true
		}
		for id, recipe := range item.Profiles {
			if strings.TrimSpace(id) == "" || len(recipe.Recipe.Layout) == 0 {
				return fmt.Errorf("profile %q in preset %q requires a replacement recipe", id, item.Name)
			}
		}
	}
	if !manifest.ModuleCode && len(declared) > 0 {
		return errors.New("every preset in a data-only module needs a definition")
	}
	return nil
}
