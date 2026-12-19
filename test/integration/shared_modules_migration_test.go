//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"
)

// TestSharedModulesMigrationKeepsLegacyCatalog applies the shared module schema
// over a legacy ZIP catalog and checks owner constraints at the database level.
func TestSharedModulesMigrationKeepsLegacyCatalog(t *testing.T) {
	database := postgresSuite.NewDatabaseAt(t, 79)
	ctx := context.Background()
	const user = "00000000-0000-0000-0000-000000000001"
	exec := func(query string, args ...any) error {
		_, err := database.Pool.Exec(ctx, query, args...)
		return err
	}
	if err := exec(`INSERT INTO modules(id,identity,name,description,updated_by) VALUES ('00000000-0000-0000-0000-0000000000a1','legacy-ui','Legacy UI','',$1)`, user); err != nil {
		t.Fatalf("legacy module: %v", err)
	}
	if err := exec(`INSERT INTO module_versions(module_id,version,manifest,has_css,archive,sha256,size,published_by) VALUES ('00000000-0000-0000-0000-0000000000a1','1.0.0','{}'::jsonb,false,'\x00'::bytea,repeat('a',64),1,$1)`, user); err != nil {
		t.Fatalf("legacy version: %v", err)
	}
	if err := database.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate shared modules: %v", err)
	}
	var versions, sequence int
	if err := database.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM module_versions), (SELECT change_sequence FROM modules WHERE identity='legacy-ui')`).Scan(&versions, &sequence); err != nil {
		t.Fatal(err)
	}
	if versions != 1 || sequence != 0 {
		t.Fatalf("legacy catalog must be preserved: versions=%d sequence=%d", versions, sequence)
	}

	if err := exec(`INSERT INTO modules(id,identity,name,description,updated_by) VALUES ('00000000-0000-0000-0000-0000000000a2','other','Other','',$1)`, user); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO module_folders(id,module_id,identity,display_name,created_by,updated_by) VALUES ('00000000-0000-0000-0000-0000000000f1','00000000-0000-0000-0000-0000000000a1','root','Root',$1,$1)`, user); err != nil {
		t.Fatal(err)
	}
	// A folder of another module cannot be a parent.
	err := exec(`INSERT INTO module_folders(id,module_id,identity,display_name,parent_id,created_by,updated_by) VALUES (gen_random_uuid(),'00000000-0000-0000-0000-0000000000a2','child','Child','00000000-0000-0000-0000-0000000000f1',$1,$1)`, user)
	if err == nil || !strings.Contains(err.Error(), "foreign key") {
		t.Fatalf("cross-owner parent must be rejected, got %v", err)
	}
	// A document cannot be placed into a folder of another module.
	err = exec(`INSERT INTO module_documents(id,module_id,type,identity,display_name,folder_id,created_by,updated_by) VALUES (gen_random_uuid(),'00000000-0000-0000-0000-0000000000a2','types','X','X','00000000-0000-0000-0000-0000000000f1',$1,$1)`, user)
	if err == nil || !strings.Contains(err.Error(), "foreign key") {
		t.Fatalf("cross-owner folder must be rejected, got %v", err)
	}
	// Identity is unique per owner and collection; owners and collections may repeat it.
	insert := `INSERT INTO module_documents(id,module_id,type,identity,display_name,created_by,updated_by) VALUES (gen_random_uuid(),$1,$2,'Airport','Airport',$3,$3)`
	for _, row := range [][2]string{{"00000000-0000-0000-0000-0000000000a1", "types"}, {"00000000-0000-0000-0000-0000000000a2", "types"}, {"00000000-0000-0000-0000-0000000000a1", "queries"}} {
		if err = exec(insert, row[0], row[1], user); err != nil {
			t.Fatalf("insert %v: %v", row, err)
		}
	}
	if err = exec(insert, "00000000-0000-0000-0000-0000000000a1", "types", user); err == nil {
		t.Fatal("duplicate identity in the same owner and collection must be rejected")
	}
	if err = exec(`INSERT INTO module_documents(id,module_id,type,identity,display_name,created_by,updated_by) VALUES (gen_random_uuid(),'00000000-0000-0000-0000-0000000000a1','auth-profiles','A','A',$1,$1)`, user); err == nil {
		t.Fatal("workspace-only collections must be rejected by the module owner")
	}
	if err = database.MigrateDownTo(ctx, 79); err != nil {
		t.Fatalf("down migration: %v", err)
	}
}

func TestLiveSharedModulesMigrationPreservesModuleHistory(t *testing.T) {
	database := postgresSuite.NewDatabaseAt(t, 80)
	ctx := context.Background()
	const userID = "00000000-0000-0000-0000-000000000001"
	const moduleID = "00000000-0000-0000-0000-0000000000a1"
	const commitID = "00000000-0000-0000-0000-0000000000b1"
	const documentID = "00000000-0000-0000-0000-0000000000c1"
	const revisionID = "00000000-0000-0000-0000-0000000000d1"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec(`INSERT INTO modules (id, identity, name, description, updated_by, draft_sequence)
		VALUES ($1, 'airport-catalog', 'Airports', '', $2, 4)`, moduleID, userID)
	exec(`INSERT INTO module_commits (id, module_id, sequence, draft_sequence, message, operation, content_hash, created_by)
		VALUES ($1, $2, 1, 3, 'Airport types', 'publish', repeat('a',64), $3)`, commitID, moduleID, userID)
	exec(`UPDATE modules SET published_commit_id = $1 WHERE id = $2`, commitID, moduleID)
	exec(`INSERT INTO module_document_revisions (id, module_id, document_type, document_id,
		document_identity, revision_number, draft_sequence, operation, snapshot, checksum, created_by)
		VALUES ($1, $2, 'types', $3, 'Airport', 1, 3, 'create', '{"displayName":"Airport name"}', 'checksum', $4)`,
		revisionID, moduleID, documentID, userID)

	if err := database.MigrateUp(ctx); err != nil {
		t.Fatal(err)
	}
	var sequence, checkpointSequence int
	var head, operation string
	if err := database.Pool.QueryRow(ctx, `SELECT m.change_sequence, m.head_commit_id::text, c.change_sequence, c.operation
		FROM modules m JOIN module_commits c ON c.id = m.head_commit_id WHERE m.id = $1`, moduleID).
		Scan(&sequence, &head, &checkpointSequence, &operation); err != nil {
		t.Fatal(err)
	}
	if sequence != 4 || head != commitID || checkpointSequence != 3 || operation != "commit" {
		t.Fatalf("unexpected module checkpoint: sequence=%d head=%s checkpointSequence=%d operation=%s",
			sequence, head, checkpointSequence, operation)
	}
	var kind, entityType, entityID, displayName, checksum string
	if err := database.Pool.QueryRow(ctx, `SELECT entity_kind, entity_type, entity_id, display_name, checksum
		FROM module_revisions WHERE id = $1`, revisionID).Scan(&kind, &entityType, &entityID, &displayName, &checksum); err != nil {
		t.Fatal(err)
	}
	if kind != "document" || entityType != "types" || entityID != documentID || displayName != "Airport name" || checksum != "checksum" {
		t.Fatalf("unexpected revision: kind=%s type=%s id=%s displayName=%s checksum=%s",
			kind, entityType, entityID, displayName, checksum)
	}

	if err := database.MigrateDownTo(ctx, 80); err != nil {
		t.Fatal(err)
	}
	if err := database.Pool.QueryRow(ctx, `SELECT operation FROM module_commits WHERE id = $1`, commitID).Scan(&operation); err != nil {
		t.Fatal(err)
	}
	if operation != "publish" {
		t.Fatalf("unexpected operation after downgrade: %s", operation)
	}
}
