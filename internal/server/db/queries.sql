-- name: GetState :one
SELECT state, version FROM app_state WHERE id = 1;

-- name: GetStateForUpdate :one
SELECT state, version FROM app_state WHERE id = 1 FOR UPDATE;

-- name: InsertState :exec
INSERT INTO app_state (id, state, version, updated_at)
VALUES (1, $1, 0, now());

-- name: UpdateState :one
UPDATE app_state
SET state = $1, version = version + 1, updated_at = now()
WHERE id = 1 AND version = $2
RETURNING version;

-- name: InsertHistory :exec
INSERT INTO state_history (state, reason) VALUES ($1, $2);

-- name: PruneHistory :exec
DELETE FROM state_history
WHERE id NOT IN (
    SELECT id FROM state_history ORDER BY id DESC LIMIT $1
);
