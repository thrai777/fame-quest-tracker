-- name: GetState :one
SELECT state FROM app_state WHERE id = 1;

-- name: UpsertState :exec
INSERT INTO app_state (id, state, updated_at)
VALUES (1, $1, now())
ON CONFLICT (id) DO UPDATE
SET state = EXCLUDED.state, updated_at = now();

-- name: InsertHistory :exec
INSERT INTO state_history (state, reason) VALUES ($1, $2);

-- name: PruneHistory :exec
DELETE FROM state_history
WHERE id NOT IN (
    SELECT id FROM state_history ORDER BY id DESC LIMIT $1
);
