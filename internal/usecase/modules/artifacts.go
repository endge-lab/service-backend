package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	domainerrors "github.com/endge-lab/service-backend/internal/domain/errors"
	"github.com/endge-lab/service-backend/internal/usecase/ports"
	"github.com/endge-lab/service-backend/internal/usecase/shared"
)

// parseArtifact validates manifest format 3: a version-less code artifact that
// declares the exports it implements. Identity must match the owning module.
func parseArtifact(data []byte, moduleIdentity, actor string) (entities.ModuleArtifact, error) {
	files, err := openArchive(data)
	if err != nil {
		return entities.ModuleArtifact{}, err
	}
	manifestFile := files["manifest.json"]
	if manifestFile == nil || files["module.js"] == nil {
		return entities.ModuleArtifact{}, errors.New("artifact requires manifest.json and module.js")
	}
	for name := range files {
		if name != "manifest.json" && name != "module.js" && name != "module.css" {
			return entities.ModuleArtifact{}, fmt.Errorf("unsupported artifact file %q", name)
		}
	}
	reader, err := manifestFile.Open()
	if err != nil {
		return entities.ModuleArtifact{}, err
	}
	defer reader.Close()
	var manifest entities.ModuleArtifactManifest
	decoder := json.NewDecoder(io.LimitReader(reader, maxManifestSize+1))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&manifest); err != nil || decoder.Decode(new(any)) != io.EOF {
		return entities.ModuleArtifact{}, errors.New("manifest.json is not a valid format 3 manifest")
	}
	if manifest.Identity != moduleIdentity {
		return entities.ModuleArtifact{}, fmt.Errorf("manifest identity %q does not match module %q", manifest.Identity, moduleIdentity)
	}
	if manifest.FormatVersion != 3 || manifest.HostAPI != 1 || len(manifest.Exports) == 0 || len(manifest.Exports) > 256 {
		return entities.ModuleArtifact{}, errors.New("artifact requires formatVersion 3, hostApi 1 and at least one export")
	}
	seen := map[string]bool{}
	for _, item := range manifest.Exports {
		probe := entities.ModuleResource{ID: item.ID, Kind: item.Kind, Contract: item.Contract, Label: defaultLabel(item.Label, item.ID)}
		entry := item.Entrypoint
		artifactID := "artifact"
		probe.Entrypoint, probe.ArtifactID = &entry, &artifactID
		if validateResource(&probe) != nil || !exportIDPattern.MatchString(item.Entrypoint) || seen[item.ID] {
			return entities.ModuleArtifact{}, fmt.Errorf("invalid or duplicate export %q", item.ID)
		}
		seen[item.ID] = true
	}
	sum := sha256.Sum256(data)
	return entities.ModuleArtifact{SHA256: hex.EncodeToString(sum[:]), HasCSS: files["module.css"] != nil, Size: len(data), Manifest: manifest, Archive: data, CreatedBy: entities.Actor{ID: actor}}, nil
}

func defaultLabel(label, fallback string) string {
	if strings.TrimSpace(label) == "" {
		return fallback
	}
	return label
}

// UploadArtifact stores immutable code once per module. JavaScript publication
// requires a platform-admin user session; personal access tokens are rejected.
func (c *Content) UploadArtifact(ctx context.Context, identity string, data []byte) (entities.ModuleArtifact, bool, error) {
	module, actor, err := c.editableModule(ctx, identity)
	if err != nil {
		return entities.ModuleArtifact{}, false, err
	}
	artifact, err := parseArtifact(data, module.Identity, actor)
	if err != nil {
		return entities.ModuleArtifact{}, false, domainerrors.InvalidInput("module_artifact_invalid", err.Error())
	}
	var saved entities.ModuleArtifact
	var created bool
	err = c.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if _, _, lockErr := c.content.LockModule(ctx, module.ID, module.Identity); lockErr != nil {
			return lockErr
		}
		var saveErr error
		saved, created, saveErr = c.content.SaveModuleArtifact(ctx, module.ID, artifact)
		return saveErr
	})
	return saved, created, contentError(err)
}

// ReadArtifactAsset returns module.js or module.css of an artifact that belongs to
// a published commit. Readers are platform admins or members of a workspace linked
// to the module, so unpublished code is never served to consumers.
func (c *Content) ReadArtifactAsset(ctx context.Context, identity, artifactID, name, workspaceID string) ([]byte, error) {
	_, err := shared.Actor(ctx)
	if err != nil {
		return nil, err
	}
	if name != "module.js" && name != "module.css" {
		return nil, domainerrors.NotFound("module_asset_not_found", "Module asset not found")
	}
	module, err := c.catalog.GetModule(ctx, identity)
	if err != nil {
		return nil, contentError(err)
	}
	platform := CanReadState(ctx)
	if !platform {
		published, inErr := c.content.ModuleArtifactInUse(ctx, module.ID, artifactID)
		if inErr != nil {
			return nil, inErr
		}
		linked := false
		if workspaceID != "" {
			linked, err = c.content.WorkspaceLinkedToModule(ctx, workspaceID, module.ID)
			if err != nil {
				return nil, err
			}
		}
		if !published || !linked {
			return nil, domainerrors.NotFound("module_asset_not_found", "Module asset not found")
		}
	}
	artifact, err := c.content.GetModuleArtifact(ctx, module.ID, artifactID, true)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return nil, domainerrors.NotFound("module_asset_not_found", "Module asset not found")
		}
		return nil, err
	}
	return (&UseCase{}).ReadAsset(artifact.Archive, name)
}
