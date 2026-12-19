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
	var versions, draft int
	if err := database.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM module_versions), (SELECT draft_sequence FROM modules WHERE identity='legacy-ui')`).Scan(&versions, &draft); err != nil {
		t.Fatal(err)
	}
	if versions != 1 || draft != 0 {
		t.Fatalf("legacy catalog must be preserved: versions=%d draft=%d", versions, draft)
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
