# AGENTS.md

Working assumptions for AI coding agents. For details, refer to the README (overview and quickest setup) and `docs/` — `docs/api.md` (API, response headers, conflict behavior), `docs/architecture.md` (authentication, state storage, concurrency), `docs/operations.md` (deployment, restore, rollback, tests), and `docs/adr/` (reasons for major technology choices). Do not duplicate them here.

## Project Overview

- A personal web app for managing help-people quests and fame points in 『ファイアーエムブレム 万紫千紅』
- API: Go (`net/http`, standard-library-centric). The frontend is React + TypeScript + Vite in `web/`, and the build output is bundled into the Go binary via `go:embed`
- Production: Cloud Run + Neon Postgres. Authentication is Google login with only one allowed account — a **single-user assumption** (multi-user support is not implemented)
- Local development runs without authentication, using JSON file storage

## Development Commands

`mise.toml` is the source of truth for tool versions (Go / Node / golangci-lint). Run `mise install` first.

```bash
# Go
gofmt -l .                  # output must be empty
go vet ./...
go test -race ./...         # Postgres integration tests run only when FQT_TEST_DATABASE_URL is set (run in CI)
golangci-lint run ./...

# Frontend (web/)
npm ci
npm run lint                # oxlint
npm run format:check        # Prettier (singleQuote / no semicolons)
npm test                    # Vitest (boundary values of pure logic)
npm run build
npm run test:e2e            # Playwright (first time only: npx playwright install chromium)

# Run locally
go run ./cmd/server         # API (loopback only by default)
cd web && npm run dev       # frontend dev server
```

CI (`.github/workflows/ci.yml`) has four jobs: go / web / docker / e2e. Run the same checks locally according to what you changed.

## Development Rules

- All changes go through a branch + Pull Request. Never push directly to `main`
- Manage improvements and bugs as GitHub Issues, and write `Closes #N` in the PR body so they close automatically on merge
- For PRs that change the UI, attach screenshots showing the change to the PR body. Take them against a locally running instance (e.g. the Playwright E2E environment) using seed data. Attach them with `gh pr create/edit --attach './shot.png#説明'` (gh 2.99.0 or later), and **never commit image files to the repository**
- When adding or changing dependencies, tools, or CI actions, do not write a version from memory; check the latest version at that moment first (including pins in `mise.toml` and base images in the Dockerfile). Leave ongoing updates to Dependabot / Renovate
- Auto-merge is only for Dependabot / Renovate bot PRs (patch/minor). Human PRs are merged manually; agents must not merge on their own

## Design Assumptions (do not break these)

- **Automatic fame accrual**: Completing a quest adds its points to the fame total; un-completing it, transitioning it to failed, or deleting a completed quest subtracts them. Editing the points of a completed quest reflects only the difference. Manual input (`PUT /api/fame`) is for corrections, and automatic accrual after an overwrite stacks on top of that value. Resending or double-submitting the same completion never double-counts (the server computes the difference from the state transition)
- **Protection against concurrent operations**: Saves are guarded by optimistic locking via a version column (on conflict, reload and return 409), a screen generation check (`X-State-Generation`; changes from a screen predating a full data replacement get 409), and an idempotency key for quest creation (`idempotencyKey` and the creation ledger `creationRecords`). The fame display uses `X-Fame-Seq` to prevent stale responses from rolling it back
- **State storage**: In Postgres, one jsonb row in the `app_state` table plus `state_history` (latest 200 entries). The server holds state in memory and writes it back. The schema is managed with goose migrations (`internal/server/migrations/`), and queries are generated with sqlc (`sqlc.yaml`; regenerate with `go tool sqlc generate`). Neon is assumed to use a direct connection, not a pooled one (see `docs/operations.md` for why; the rationale for the jsonb state model is in `docs/adr/0001-state-as-jsonb.md`)
- **Authentication is fail-closed**: If any authentication environment variable is set, all of them are required. In a public configuration (when `FQT_DATABASE_URL` is set), the server refuses to start if authentication is not configured. Locally (file storage, no authentication), the default listen address is loopback only
- Validate input strictly (unknown fields, distinguishing missing vs. null vs. 0, upper limits). Do not lower the existing validation standard

## Prohibited

- Do not write connection details — connection strings, hostnames, public URLs, project numbers, region names, etc. — in the README, `docs/`, code, logs, PRs, or Issues (this is a public repository, so run logs are public too)
- Keep secrets (DB connection strings, OAuth secrets, session keys, etc.) only in Secret Manager. Never write them in the repository, chat, or PRs
- Do not use copyrighted assets, images, or fonts (the design is built only from system fonts and CSS)

## Deployment

- When CI succeeds after a merge to `main`, deployment happens automatically (traffic switches after the candidate revision passes its health check, and rolls back automatically on failure). In other words, **merge = production release**, so confirm all CI checks pass before merging
- A successful PR CI run alone does not deploy. Connection details are passed via GitHub Actions variables and masked in logs. Deployment, restore, and rollback procedures are in `docs/operations.md`; the safety conditions are recorded in `docs/adr/0004-auto-deploy-safety.md`
