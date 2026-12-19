-- +goose Up
-- An existing module keeps its sequence, history and last checkpoint.
ALTER TABLE modules RENAME COLUMN draft_sequence TO change_sequence;
ALTER TABLE modules RENAME COLUMN published_commit_id TO head_commit_id;
ALTER TABLE modules RENAME CONSTRAINT modules_published_commit_fk TO modules_head_commit_fk;

ALTER TABLE module_commits RENAME COLUMN draft_sequence TO change_sequence;
ALTER TABLE module_commits DROP CONSTRAINT module_commits_operation_check;
UPDATE module_commits SET operation = 'commit' WHERE operation = 'publish';
ALTER TABLE module_commits ADD CONSTRAINT module_commits_operation_check
    CHECK (operation IN ('commit', 'restore', 'transfer'));

ALTER TABLE module_document_revisions RENAME TO module_revisions;
ALTER TABLE module_revisions RENAME COLUMN draft_sequence TO change_sequence;
ALTER TABLE module_revisions RENAME COLUMN document_type TO entity_type;
ALTER TABLE module_revisions RENAME COLUMN document_id TO entity_id;
ALTER TABLE module_revisions RENAME COLUMN document_identity TO entity_identity;
ALTER TABLE module_revisions ALTER COLUMN entity_id TYPE TEXT USING entity_id::text;
ALTER TABLE module_revisions
    ALTER COLUMN entity_type SET DEFAULT '',
    ADD COLUMN entity_kind TEXT NOT NULL DEFAULT 'document'
        CHECK (entity_kind IN ('document', 'folder', 'resource')),
    ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE module_revisions ALTER COLUMN entity_kind DROP DEFAULT;
UPDATE module_revisions SET display_name = COALESCE(NULLIF(snapshot->>'displayName', ''), entity_identity);
DROP INDEX module_document_revisions_lookup_idx;
CREATE INDEX module_revisions_entity_idx
    ON module_revisions (module_id, entity_kind, entity_type, entity_id, created_at DESC);
CREATE INDEX module_revisions_sequence_idx
    ON module_revisions (module_id, change_sequence DESC, created_at DESC);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM module_revisions WHERE entity_kind <> 'document') THEN
        RAISE EXCEPTION 'Cannot downgrade live module history containing folder or resource revisions';
    END IF;
END
$$;
-- +goose StatementEnd

DROP INDEX module_revisions_sequence_idx;
DROP INDEX module_revisions_entity_idx;
ALTER TABLE module_revisions
    ALTER COLUMN entity_type DROP DEFAULT,
    DROP COLUMN entity_kind,
    DROP COLUMN display_name,
    ALTER COLUMN entity_id TYPE UUID USING entity_id::uuid;
ALTER TABLE module_revisions RENAME COLUMN entity_identity TO document_identity;
ALTER TABLE module_revisions RENAME COLUMN entity_id TO document_id;
ALTER TABLE module_revisions RENAME COLUMN entity_type TO document_type;
ALTER TABLE module_revisions RENAME COLUMN change_sequence TO draft_sequence;
ALTER TABLE module_revisions RENAME TO module_document_revisions;
CREATE INDEX module_document_revisions_lookup_idx
    ON module_document_revisions (module_id, document_type, document_id, created_at DESC);

ALTER TABLE module_commits DROP CONSTRAINT module_commits_operation_check;
UPDATE module_commits SET operation = 'publish' WHERE operation = 'commit';
ALTER TABLE module_commits ADD CONSTRAINT module_commits_operation_check
    CHECK (operation IN ('publish', 'restore', 'transfer'));
ALTER TABLE module_commits RENAME COLUMN change_sequence TO draft_sequence;

ALTER TABLE modules RENAME CONSTRAINT modules_head_commit_fk TO modules_published_commit_fk;
ALTER TABLE modules RENAME COLUMN head_commit_id TO published_commit_id;
ALTER TABLE modules RENAME COLUMN change_sequence TO draft_sequence;
