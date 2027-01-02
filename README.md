# fame-quest-tracker

『ファイアーエムブレム 万紫千紅』の「人助け」クエストと名声ポイントを管理する、個人用のWebアプリです。

名声レベルは周回に引き継がれないため、ルートごとに「期日までに・あと何ポイント必要か」を把握するのが地味に大変です。このアプリはその管理を肩代わりします。

## 機能

- クエスト一覧：名前・名声pt・ゲーム内期日・状態（未受注／進行中／完了／失敗）
- 納品系クエストの進捗カウンタ（例：野菜 16/30）
- 名声レベル計算：現在のptから現在レベルと次レベルまでの残りptを表示。クエストを完了すると名声ptが自動で加算され、完了を取り消すと減算される（手動入力での修正も可能）
- 期日アラート：現在のゲーム内日付（ヘッダーで手入力・保存）から期日までの残り日数を出し、危ない順に並び替えて色分け（1か月＝30日で計算）
- データの保存とJSONエクスポート

## 技術構成

| 層 | 技術 |
|---|---|
| API | Go (net/http, 標準ライブラリ中心) |
| フロントエンド | React + TypeScript + Vite（`web/`。ビルド成果物は `go:embed` でGoバイナリに同梱） |
| 保存 | 本番は Neon Postgres（状態JSONを jsonb 1行＋履歴テーブル、sqlc＋goose）。ローカルはJSONファイル |
| 認証 | Googleログイン（許可アカウントは1つだけ。`/health` のみ除外） |
| インフラ | Cloud Run + Neon（イメージ1つで完結、max-instances 1） |
| CI | GitHub Actions（go / web / docker / e2e の4ジョブ） |
| デプロイ | `main` へのマージでCI成功後に自動デプロイ（候補リビジョンの確認後に切替、失敗時は自動切戻し） |

## セットアップ（最短手順）

ツール（Go / Node）のバージョンは [mise](https://mise.jdx.dev/) で管理しています（`mise.toml` が正）。

```bash
# ツール導入
mise install

# APIサーバー起動（デフォルト 127.0.0.1:8080。認証なしの既定待受はループバックのみで、ネットワークから到達できる第三者に編集・削除させない。明示的に開く場合は FQT_BIND_HOST=0.0.0.0）
go run ./cmd/server

# 動作確認
curl http://localhost:8080/health
curl http://localhost:8080/api/quests
```

フロントエンドの開発サーバー（要 API 起動）:

```bash
cd web
npm install
npm run dev   # http://localhost:5173
```

フロント固有の手順は [web/README.md](web/README.md) を参照してください。

## ドキュメント

詳細は `docs/` 配下に分けています。

| ドキュメント | 内容 |
|---|---|
| [api/openapi.yaml](api/openapi.yaml) | API定義（OpenAPI）。エンドポイント・型・応答ヘッダー（`X-Fame-*` / `X-State-Generation`）・競合時の仕様の正 |
| [docs/architecture.md](docs/architecture.md) | 全体構成、認証（Googleログイン）、状態の保存、同時実行の保護 |
| [docs/operations.md](docs/operations.md) | デプロイ（Cloud Run + Neon）、バックアップからの復元、切戻し、テスト、開発・依存更新ルール |
| [docs/adr/](docs/adr/README.md) | 主要な技術選定の理由（状態のjsonb保存、フロント同梱、Googleログイン、自動デプロイの安全条件） |

API の型の正は `api/openapi.yaml` で、Go（`internal/api/`）と TypeScript（`web/src/api/`）の型はそこから生成してコミットします。スキーマを変えたら `mise run generate:api` で両側を再生成してください（生成物がずれていないかは CI の go / web ジョブで差分チェックします）。

接続先情報（接続文字列・ホスト名・公開URL・プロジェクト番号・リージョン名）は、公開リポジトリのためドキュメントにも書きません。

## ロードマップ

- [x] v0.0 プロジェクト雛形（ヘルスチェック＋クエスト一覧API）
- [x] クエストの状態変更API
- [x] クエスト追加API＋追加フォーム
- [x] クエスト編集・削除API＋編集フォーム・削除確認ダイアログ
- [x] クエスト完了時の名声ポイント自動加算（取消・編集差分・削除時の減算含む）
- [x] Reactフロント（一覧画面・状態切り替え）
- [x] 納品カウンタと名声レベル計算
- [x] JSONファイルへの永続化とエクスポート
- [x] 期日アラート（ゲーム内日付の手入力＋残り日数の色分け・並び替え）
- [x] 保存層のPostgres対応（sqlc＋goose、履歴テーブル）
- [x] デプロイ準備（フロント同梱＋Googleログイン＋Dockerfile）
- [x] Cloud Run + Neon へ公開（v0.1）
- [x] Playwright E2Eテスト（主要フロー、CIでも実行）
- [x] フロントエンドのユニットテスト（Vitest、計算ロジックの境界値、CIでも実行）
- [x] デプロイ自動化（GitHub Actions＋Workload Identity Federation、CI成功後にCloud Runへ）
- [x] デザイン・UX見直し（ゲームUI風ダーク：深紫＋金色の二重枠、明朝体の見出し、名声進捗バー。素材・Webフォント不使用）
- [ ] 独自ドメイン（v0.2）

## ライセンス

MIT
