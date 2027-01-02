# AGENTS.md

AIコーディングエージェント向けの作業前提。詳細は README（概要と最短の起動手順）、`api/openapi.yaml`（API定義の正。エンドポイント・型・応答ヘッダー・競合時の仕様）と `docs/` — `docs/architecture.md`（認証・状態保存・同時実行）、`docs/operations.md`（デプロイ・復元・切戻し・テスト）、`docs/adr/`（主要な技術選定の理由）— を参照すること（ここでは重複させない）。

## プロジェクト概要

- 『ファイアーエムブレム 万紫千紅』の人助けクエストと名声ポイントを管理する個人用Webアプリ
- API: Go（net/http、標準ライブラリ中心）。フロントエンドは `web/` の React + TypeScript + Vite で、ビルド成果物は `go:embed` でGoバイナリに同梱される
- 本番: Cloud Run + Neon Postgres。認証はGoogleログインで、許可アカウントは1つだけの**単一ユーザー前提**（複数ユーザー対応は未実装）
- ローカル開発は認証なし・JSONファイル保存で動く

## 開発コマンド

ツール（Go / Node / golangci-lint）のバージョンは `mise.toml` が正。まず `mise install` すること。

```bash
# Go
gofmt -l .                  # 出力が空であること
go vet ./...
go test -race ./...         # Postgres統合テストは FQT_TEST_DATABASE_URL 設定時のみ（CIで実行）
golangci-lint run ./...

# フロントエンド（web/）
npm ci
npm run lint                # oxlint
npm run format:check        # Prettier（singleQuote / セミコロンなし）
npm test                    # Vitest（純粋ロジックの境界値）
npm run build
npm run test:e2e            # Playwright（初回のみ npx playwright install chromium）

# API型の再生成（api/openapi.yaml が正。生成物はコミットし、CIで差分チェック）
mise run generate:api       # Go（internal/api/）と TypeScript（web/src/api/）の両側

# ローカル起動
go run ./cmd/server         # API（既定はループバックのみ）
cd web && npm run dev       # フロント開発サーバー
```

CI（`.github/workflows/ci.yml`）は go / web / docker / e2e の4ジョブ。変更箇所に応じてローカルでも同じ確認を回すこと。

## 開発ルール

- 変更は必ずブランチ + Pull Request 経由。`main` へ直接pushしない
- 改善・不具合はGitHub Issueで管理し、PR本文に `Closes #N` を書いてマージ時に自動クローズさせる
- 画面（UI）を変更するPRでは、変更が分かるスクリーンショットをPR本文に貼る。撮影はPlaywrightのE2E環境等でローカル起動し、シードデータの画面で行う。貼り付けは `gh pr create/edit --attach './shot.png#説明'`（gh 2.99.0以降）を使い、**画像ファイルをリポジトリにコミットしない**
- 依存ライブラリ・ツール・CIアクションを追加／変更するときは、記憶にあるバージョンを書かず、その時点の最新バージョンを確認してから書く（`mise.toml` のピンやDockerfileのベースイメージも含む）。継続的な更新はDependabot / Renovateに任せる
- 自動マージはDependabot / RenovateのボットPR（patch/minor）のみ。人間のPRは手動マージで、エージェントが勝手にマージしない

## 設計の前提（壊さないこと）

- **名声の自動加算**: クエスト完了でポイントが名声合計に加算され、完了取消・失敗への遷移・完了済みクエストの削除で減算される。完了済みクエストのポイント編集は差分だけ反映。手動入力（`PUT /api/fame`）は修正用で、上書き後の自動加算はその値に積み上がる。同じ完了の再送・二重送信で二重加算されない（サーバー側で状態遷移から差分を計算する）
- **並行操作の保護**: 保存はバージョン列による楽観的ロック（競合時は再読込して409）、画面の世代チェック（`X-State-Generation`、全データ置き換え前の画面からの変更は409）、クエスト作成の冪等キー（`idempotencyKey` と作成台帳 `creationRecords`）で守る。名声表示は `X-Fame-Seq` で古い応答による巻き戻りを防ぐ
- **状態の保存**: Postgresでは `app_state` テーブルの jsonb 1行 + `state_history`（直近200件）。サーバーは状態をメモリに保持して書き戻す。スキーマはgooseマイグレーション（`internal/server/migrations/`）、クエリはsqlc生成（`sqlc.yaml`、再生成は `go tool sqlc generate`）。Neonはプール接続ではなく直接接続が前提（理由は `docs/operations.md`、jsonb状態モデルの理由は `docs/adr/0001-state-as-jsonb.md`）
- **認証はfail-closed**: 認証系環境変数が1つでもあれば全部必須。公開構成（`FQT_DATABASE_URL` 設定時）で認証未設定なら起動を拒否する。ローカル（ファイル保存・認証なし）の既定待受はループバックのみ
- 入力検証は厳格に（未知フィールド・欠落とnullと0の区別・上限値）。既存の検証水準を下げない
- **API型の正は `api/openapi.yaml`**。Go型は `internal/api/`（oapi-codegen、設定 `api/oapi-codegen.yaml`）、TypeScript型は `web/src/api/`（orval、ツールは `api/` に分離。openapi-typescript等はTypeScript 5系コンパイラAPI依存で7系では生成できないため使わない）に生成してコミットする。再生成は `mise run generate:api`（片側だけなら `mise run generate:api:go` / `mise run generate:api:ts`）に一本化し、CI の go / web ジョブがそれぞれ生成差分をチェックする（sqlc と同じ方式）。編集PUTの3状態（欠落／ゼロ値／null）と `base` 照合は生成型で区別できないため手書き（`optional[T]`）のまま。生成型の必須フィールドの欠落・null区別は `hasRequiredFields` / `hasNullField` で担保する

## 禁止事項

- README・`docs/`・コード・ログ・PR・Issueに、接続文字列・ホスト名・公開URL・プロジェクト番号・リージョン名などの接続先情報を書かない（公開リポジトリのため実行ログも公開される）
- シークレット（DB接続文字列、OAuthシークレット、セッション鍵等）はSecret Managerのみに置く。リポジトリ・チャット・PRに書かない
- 著作権のある素材・画像・フォントを使わない（デザインはシステムフォントとCSSのみで構成している）

## デプロイ

- `main` へのマージでCIが成功すると自動デプロイされる（候補リビジョンのヘルスチェック後にトラフィック切替、失敗時は自動で戻す）。つまり**マージ＝本番反映**なので、マージ前にCI全通過を確認すること
- PRのCI成功だけではデプロイされない。接続先はGitHub Actionsのvariablesで渡し、ログではマスクしている。デプロイ・復元・切戻しの手順は `docs/operations.md`、安全条件は `docs/adr/0004-auto-deploy-safety.md` に記録している
