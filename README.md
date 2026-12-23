# fame-quest-tracker

『ファイアーエムブレム 万紫千紅』の「人助け」クエストと名声ポイントを管理する、個人用のWebアプリです。

名声レベルは周回に引き継がれないため、ルートごとに「期日までに・あと何ポイント必要か」を把握するのが地味に大変です。このアプリはその管理を肩代わりします。

## 機能（予定）

- クエスト一覧：名前・名声pt・ゲーム内期日・状態（未受注／進行中／完了／失敗）
- 納品系クエストの進捗カウンタ（例：野菜 16/30）
- 名声レベル計算：現在のptから現在レベルと次レベルまでの残りptを表示
- 期日アラート：現在のゲーム内日付（ヘッダーで手入力・保存）から期日までの残り日数を出し、危ない順に並び替えて色分け（1か月＝30日で計算）
- データの保存とJSONエクスポート／インポート

## 技術構成

| 層 | 技術 |
|---|---|
| API | Go (net/http, 標準ライブラリ中心) |
| フロントエンド | React + TypeScript + Vite（`web/`、実装予定） |
| インフラ | Cloudflare Pages（フロント）＋ Cloudflare Tunnel（API） |
| CI | GitHub Actions（go vet / go test） |

## セットアップ

ツール（Go / Node）のバージョンは [mise](https://mise.jdx.dev/) で管理しています（`mise.toml` が正）。

```bash
# ツール導入
mise install

# APIサーバー起動（デフォルト :8080）
go run ./cmd/server

# 動作確認
curl http://localhost:8080/health
curl http://localhost:8080/api/quests
```

フロントエンド（要 API 起動）:

```bash
cd web
npm install
npm run dev   # http://localhost:5173
```

## API

| メソッド | パス | 説明 |
|---|---|---|
| GET | `/health` | ヘルスチェック |
| GET | `/api/quests` | クエスト一覧 |
| PATCH | `/api/quests/{id}` | クエストの状態・納品個数の変更（ボディ: `{"status": "completed"}`、`{"collected": 17}`、または差分 `{"collectedDelta": 1}`） |
| GET | `/api/fame` | 名声合計ptの取得 |
| PUT | `/api/fame` | 名声合計ptの設定（ボディ: `{"total": 4870}`） |
| GET | `/api/date` | 現在のゲーム内日付の取得 |
| PUT | `/api/date` | 現在のゲーム内日付の設定（ボディ: `{"date": "7/29"}`、空文字でクリア） |
| GET | `/api/export` | 全データ（名声合計＋クエスト）のJSONダウンロード |
| POST | `/api/import` | エクスポートしたJSONで全データを置き換え（上限約1MB） |

データの保存先は2通りある。

- **Postgres**（環境変数 `FQT_DATABASE_URL` を設定した場合。Neon のプール用接続文字列を想定）: 状態JSONを `app_state` テーブルの jsonb 1行に保存する。スキーマは goose のマイグレーション（`internal/server/migrations/`）で起動時に適用され、クエリは sqlc（`sqlc.yaml`、`go tool sqlc generate` で再生成）で生成する。保存のたびに置き換え前の状態が `state_history` テーブルへ退避され（直近200件）、インポート前の状態も理由 `import` で残る。サーバーは状態をメモリに保持して書き戻すが、バージョン列による楽観的ロックで、改訂切替中に新旧インスタンスが重なっても古い状態で上書きしない（競合した側は再読込して 409 を返す）。競合自体を避けるため、Cloud Run では最大インスタンス数1での運用を推奨する。
- **JSONファイル**（デフォルト。`data/quests.json`、環境変数 `FQT_DATA_FILE` で変更可）: ファイルが無ければ初期データで作成され、変更のたびに原子的に書き換えられる。壊れたファイルは上書きせず起動エラーになる。置き換え前の状態は `data/quests.json.bak` に退避される。

インポートはフォーマットバージョンと必須項目（`fameTotal` / `quests`）を検証し、欠けたファイルでは置き換えない。インポートのたびに状態の世代（`X-State-Generation` ヘッダー）が進み、古い世代からの変更は 409 で拒否される。

PATCH・PUT（名声合計／ゲーム内日付）はボディ上限 4KB（末尾の空白も含めて判定）。サーバーに環境変数 `FQT_API_TOKEN` を設定すると、変更系リクエスト（PATCH、PUT `/api/fame`、PUT `/api/date`、POST `/api/import`）に `X-API-Token` ヘッダー（同値）が必須になり、なしでは 401 になる（未設定なら認証なし）。

トークンはローカル開発専用。`web/.env.local` の `VITE_API_TOKEN` に同値を入れると、ローカルで動かすフロントから PATCH できる。ただし `VITE_API_TOKEN` はビルド後の JavaScript に埋め込まれるため、公開するフロントのビルドには絶対に設定しないこと。公開ビルドはトークンなし＝PATCH は 401 になるので、公開デモは閲覧のみになる。トークンなしで API を公開すると誰でも PATCH できてしまうので、公開運用する場合は Cloudflare Tunnel / Access などで API への到達自体を制限すること。

## テスト

```bash
go vet ./...
go test -race ./...
```

## ロードマップ

- [x] v0.0 プロジェクト雛形（ヘルスチェック＋クエスト一覧API）
- [x] クエストの状態変更API（追加APIは今後）
- [x] Reactフロント（一覧画面・状態切り替え）
- [x] 納品カウンタと名声レベル計算
- [x] JSONファイルへの永続化とエクスポート／インポート
- [x] 期日アラート（ゲーム内日付の手入力＋残り日数の色分け・並び替え）
- [x] 保存層のPostgres対応（sqlc＋goose、履歴テーブル）
- [ ] Cloudflare Pages公開（v0.1）
- [ ] 独自ドメイン＋Tunnel＋Access（v0.2）

## 依存関係の更新ルール

- ライブラリ（Go モジュール / npm）と GitHub Actions の更新は、Dependabot が週次で PR を作成する。CI が通ったものから取り込む
- ツール（Go / Node）のバージョンは `mise.toml` で管理し、更新は動作確認のうえ PR で上げる

## ライセンス

MIT
