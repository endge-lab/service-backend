-- +goose Up
-- Shared modules own their own documents, folders, resources and commit history.
-- Workspace document tables keep their workspace-only constraints; a module is
-- never modelled as a hidden workspace. See docs/agents/modules.md.

ALTER TABLE modules
    ADD COLUMN draft_sequence BIGINT NOT NULL DEFAULT 0 CHECK (draft_sequence >= 0),
    ADD COLUMN published_commit_id UUID;

-- Immutable code artifacts. Identical bytes are stored once per module and are
-- reused by every commit that references them.
CREATE TABLE module_artifacts
(
    id         UUID PRIMARY KEY     DEFAULT gen_random_uuid(),
    module_id  UUID        NOT NULL REFERENCES modules (id),
    manifest   JSONB       NOT NULL,
    has_css    BOOLEAN     NOT NULL,
    archive    BYTEA       NOT NULL,
    sha256     TEXT        NOT NULL CHECK (char_length(sha256) = 64),
    size       INTEGER     NOT NULL CHECK (size = octet_length(archive)),
    created_by UUID        NOT NULL REFERENCES service_users (id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (module_id, sha256),
    UNIQUE (module_id, id)
);

CREATE TABLE module_folders
(
    id           UUID PRIMARY KEY     DEFAULT gen_random_uuid(),
    module_id    UUID        NOT NULL REFERENCES modules (id),
    identity     TEXT        NOT NULL,
    display_name TEXT        NOT NULL,
    description  TEXT,
    parent_id    UUID,
    meta         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    deleted_at   TIMESTAMPTZ,
    revision     INTEGER     NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_by   UUID        NOT NULL REFERENCES service_users (id),
    updated_by   UUID        NOT NULL REFERENCES service_users (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (module_id, identity),
    UNIQUE (module_id, id),
    CHECK (parent_id IS NULL OR parent_id <> id),
    -- A parent always belongs to the same module.
    FOREIGN KEY (module_id, parent_id) REFERENCES module_folders (module_id, id) DEFERRABLE INITIALLY DEFERRED
);

-- Documents use the same collection names, payload and DTO as workspace documents.
-- The technical reference is unique per owner and collection.
CREATE TABLE module_documents
(
    id           UUID PRIMARY KEY,
    module_id    UUID        NOT NULL REFERENCES modules (id),
    type         TEXT        NOT NULL CHECK (type IN ('types', 'queries', 'stores', 'compositions', 'components',
                                                       'computations', 'converters', 'filters', 'styles',
                                                       'i18n-bundles', 'mocks', 'data-views', 'updates')),
    identity     TEXT        NOT NULL,
    display_name TEXT        NOT NULL,
    description  TEXT,
    folder_id    UUID,
    data         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    meta         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    exported     BOOLEAN     NOT NULL DEFAULT FALSE,
    active       BOOLEAN     NOT NULL DEFAULT TRUE,
    deleted_at   TIMESTAMPTZ,
    revision     INTEGER     NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_by   UUID        NOT NULL REFERENCES service_users (id),
    updated_by   UUID        NOT NULL REFERENCES service_users (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (module_id, type, identity),
    FOREIGN KEY (module_id, folder_id) REFERENCES module_folders (module_id, id)
);

-- Exported runtime resources: declarative presets and code renderers.
CREATE TABLE module_resources
(
    module_id   UUID        NOT NULL REFERENCES modules (id),
    export_id   TEXT        NOT NULL,
    kind        TEXT        NOT NULL CHECK (kind IN ('renderer', 'timeline-preset')),
    contract    TEXT        NOT NULL,
    label       TEXT        NOT NULL,
    description TEXT,
    folder_id   UUID,
    artifact_id UUID,
    entrypoint  TEXT,
    definition  JSONB,
    deleted_at  TIMESTAMPTZ,
    revision    INTEGER     NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_by  UUID        NOT NULL REFERENCES service_users (id),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (module_id, export_id),
    FOREIGN KEY (module_id, folder_id) REFERENCES module_folders (module_id, id),
    FOREIGN KEY (module_id, artifact_id) REFERENCES module_artifacts (module_id, id),
    CHECK (artifact_id IS NOT NULL OR definition IS NOT NULL),
    CHECK ((artifact_id IS NULL) = (entrypoint IS NULL))
);

-- Draft history of module documents, including history carried over by an owner transfer.
CREATE TABLE module_document_revisions
(
    id                    UUID PRIMARY KEY     DEFAULT gen_random_uuid(),
    module_id             UUID        NOT NULL REFERENCES modules (id),
    document_type         TEXT        NOT NULL,
    document_id           UUID        NOT NULL,
    document_identity     TEXT        NOT NULL,
    revision_number       INTEGER     NOT NULL CHECK (revision_number > 0),
    draft_sequence        BIGINT      NOT NULL,
    operation             TEXT        NOT NULL CHECK (operation IN ('create', 'update', 'delete', 'restore', 'transfer', 'history')),
    origin_workspace_id   UUID REFERENCES workspaces (id),
    snapshot              JSONB       NOT NULL,
    checksum              TEXT        NOT NULL,
    created_by            UUID        NOT NULL REFERENCES service_users (id),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX module_document_revisions_lookup_idx
    ON module_document_revisions (module_id, document_type, document_id, created_at DESC);

-- One published state per module. Each commit stores the complete immutable snapshot.
CREATE TABLE module_commits
(
    id               UUID PRIMARY KEY     DEFAULT gen_random_uuid(),
    module_id        UUID        NOT NULL REFERENCES modules (id),
    parent_commit_id UUID REFERENCES module_commits (id),
    sequence         BIGINT      NOT NULL CHECK (sequence > 0),
    draft_sequence   BIGINT      NOT NULL,
    message          TEXT        NOT NULL,
    operation        TEXT        NOT NULL CHECK (operation IN ('publish', 'restore', 'transfer')),
    restored_from_id UUID REFERENCES module_commits (id),
    content_hash     TEXT        NOT NULL CHECK (char_length(content_hash) = 64),
    created_by       UUID        NOT NULL REFERENCES service_users (id),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (module_id, sequence),
    UNIQUE (module_id, id)
);

ALTER TABLE modules
    ADD CONSTRAINT modules_published_commit_fk FOREIGN KEY (id, published_commit_id)
        REFERENCES module_commits (module_id, id) DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE module_commit_documents
(
    commit_id     UUID    NOT NULL REFERENCES module_commits (id) ON DELETE CASCADE,
    document_id   UUID    NOT NULL,
    document_type TEXT    NOT NULL,
    identity      TEXT    NOT NULL,
    exported      BOOLEAN NOT NULL,
    delivered     BOOLEAN NOT NULL,
    snapshot      JSONB   NOT NULL,
    checksum      TEXT    NOT NULL,
    PRIMARY KEY (commit_id, document_type, identity)
);

CREATE TABLE module_commit_folders
(
    commit_id UUID  NOT NULL REFERENCES module_commits (id) ON DELETE CASCADE,
    folder_id UUID  NOT NULL,
    identity  TEXT  NOT NULL,
    snapshot  JSONB NOT NULL,
    PRIMARY KEY (commit_id, identity)
);

CREATE TABLE module_commit_resources
(
    commit_id   UUID  NOT NULL REFERENCES module_commits (id) ON DELETE CASCADE,
    export_id   TEXT  NOT NULL,
    artifact_id UUID REFERENCES module_artifacts (id),
    snapshot    JSONB NOT NULL,
    PRIMARY KEY (commit_id, export_id)
);

-- Workspace subscription by stable module identity. It does not activate runtime code.
CREATE TABLE workspace_modules
(
    workspace_id UUID        NOT NULL REFERENCES workspaces (id),
    module_id    UUID        NOT NULL REFERENCES modules (id),
    created_by   UUID        NOT NULL REFERENCES service_users (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, module_id)
);
CREATE INDEX workspace_modules_module_idx ON workspace_modules (module_id);

-- Workspace commits remember module links, like installed integrations.
CREATE TABLE workspace_commit_modules
(
    commit_id       UUID NOT NULL REFERENCES workspace_commits (id) ON DELETE CASCADE,
    module_identity TEXT NOT NULL,
    PRIMARY KEY (commit_id, module_identity)
);

-- Idempotency record of owner transfers (workspace -> module).
CREATE TABLE module_transfers
(
    request_id   UUID PRIMARY KEY,
    module_id    UUID        NOT NULL REFERENCES modules (id),
    workspace_id UUID        NOT NULL REFERENCES workspaces (id),
    commit_id    UUID        NOT NULL REFERENCES module_commits (id),
    result       JSONB       NOT NULL,
    created_by   UUID        NOT NULL REFERENCES service_users (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE module_transfers;
DROP TABLE workspace_commit_modules;
DROP TABLE workspace_modules;
DROP TABLE module_commit_resources;
DROP TABLE module_commit_folders;
DROP TABLE module_commit_documents;
ALTER TABLE modules DROP CONSTRAINT modules_published_commit_fk;
DROP TABLE module_commits;
DROP TABLE module_document_revisions;
DROP TABLE module_resources;
DROP TABLE module_documents;
DROP TABLE module_folders;
DROP TABLE module_artifacts;
ALTER TABLE modules DROP COLUMN published_commit_id, DROP COLUMN draft_sequence;
