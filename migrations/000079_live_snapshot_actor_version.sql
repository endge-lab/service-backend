-- +goose Up
CREATE TABLE live_snapshot_actor_version (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    version UUID NOT NULL DEFAULT gen_random_uuid()
);

INSERT INTO live_snapshot_actor_version DEFAULT VALUES;

-- +goose StatementBegin
CREATE FUNCTION bump_live_snapshot_actor_version() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE live_snapshot_actor_version SET version = gen_random_uuid() WHERE singleton;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER live_snapshot_actor_changed
AFTER UPDATE OF username, display_name ON service_users
FOR EACH ROW
WHEN (OLD.username IS DISTINCT FROM NEW.username OR OLD.display_name IS DISTINCT FROM NEW.display_name)
EXECUTE FUNCTION bump_live_snapshot_actor_version();

-- +goose Down
DROP TRIGGER live_snapshot_actor_changed ON service_users;
DROP FUNCTION bump_live_snapshot_actor_version();
DROP TABLE live_snapshot_actor_version;
