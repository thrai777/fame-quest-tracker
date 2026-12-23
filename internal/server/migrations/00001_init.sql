-- +goose Up
CREATE TABLE app_state (
    id         smallint PRIMARY KEY CHECK (id = 1),
    state      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE state_history (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    state      jsonb NOT NULL,
    reason     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE state_history;
DROP TABLE app_state;
