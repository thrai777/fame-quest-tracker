# web

React + TypeScript + Vite のフロントエンドです。全体のセットアップはリポジトリ直下の [README](../README.md)、API・応答ヘッダーの仕様は [api/openapi.yaml](../api/openapi.yaml) を参照してください。

## 開発

前提: Go API が `http://localhost:8080` で起動していること（リポジトリ直下で `go run ./cmd/server`）。

```bash
npm install
npm run dev   # http://localhost:5173 （/api と /health は Vite の proxy で API へ転送）
npm run build # 型チェック + 本番ビルド（成果物は Docker ビルド時に Go バイナリへ同梱される）
```

## フロント固有のコマンド

```bash
npm run lint         # oxlint
npm run format:check # Prettier (singleQuote / no semicolons)
npm test             # Vitest（純粋ロジックの境界値）
npm run test:e2e     # Playwright（初回のみ: npx playwright install chromium）
```

API 型（`src/api/schema.d.ts`）は `api/openapi.yaml` から生成するので手で編集しない。スキーマを変えたらリポジトリ直下で `mise run generate:api`（TypeScript 側だけなら `mise run generate:api:ts`）を実行して生成物を更新する。

テストの対象範囲やCIとの対応は [docs/operations.md](../docs/operations.md#テスト) を参照してください。
