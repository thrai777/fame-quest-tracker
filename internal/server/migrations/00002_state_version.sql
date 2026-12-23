-- +goose Up
-- Optimistic locking: every save increments version and only
-- succeeds when the stored version still matches the one the
-- writer loaded, so overlapping instances (e.g. during a Cloud
-- Run revision rollout) cannot silently overwrite each other.
ALTER TABLE app_state ADD COLUMN version bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE app_state DROP COLUMN version;
