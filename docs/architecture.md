# アーキテクチャ

fame-quest-tracker の構成・認証主体・状態の持ち方・同時実行の保護をまとめます。API の詳細（エンドポイント・型・応答ヘッダー・競合時の仕様）は [api/openapi.yaml](../api/openapi.yaml)、デプロイ・復元・切戻しは [operations.md](operations.md)、主要な技術選定の理由は [adr/](adr/README.md) を参照してください。

## 全体構成

- API は Go（`net/http`、標準ライブラリ中心）で、フロントエンド（React + TypeScript + Vite、`web/`）のビルド成果物は Docker ビルド時に Go バイナリへ同梱される（`go:embed`）ので、イメージ1つで完結する。
- 本番は Cloud Run + Neon Postgres。認証は Google ログインで、許可するアカウントは1つだけの**単一ユーザー前提**（複数ユーザー対応は未実装）。
- ローカル開発は認証なし・JSONファイル保存で動く。
- API 型の正は `api/openapi.yaml`（OpenAPI）で、Go（`internal/api/`、oapi-codegen）と TypeScript（`web/src/api/`、openapi-typescript）の型はそこから生成してコミットする。再生成は `mise run generate:api`、生成物のずれは CI の go / web ジョブの差分チェックで検出する。認証系（`/auth/*`）と静的配信はブラウザ遷移用で JSON API ではないため OpenAPI の対象外。

## 認証（Googleログイン）

公開運用では閲覧も含め全体をGoogleログインで守る（`/health` のみ除外）。許可するアカウントは1つだけ。

| 環境変数 | 内容 |
| --- | --- |
| `FQT_GOOGLE_CLIENT_ID` | Google Cloud の OAuth クライアントID |
| `FQT_GOOGLE_CLIENT_SECRET` | 同シークレット |
| `FQT_ALLOWED_EMAIL` | ログインを許可するGoogleアカウントのメールアドレス |
| `FQT_SESSION_SECRET` | セッションCookieの署名鍵（ランダムな長い文字列） |
| `FQT_OAUTH_REDIRECT_URL` | 任意。未設定ならリクエストのホストから `https://<host>/auth/callback` を組み立てる |

Google Cloud 側では OAuth クライアント（ウェブアプリケーション）を作り、承認済みリダイレクトURIに `https://<公開ホスト>/auth/callback` を登録する。ログイン後は30日有効な署名付きCookieでセッションを保持する。`/auth/logout` でログアウト。

どれか1つでも設定されていれば全部必須で、不足すると起動エラー。公開構成（`FQT_DATABASE_URL` 設定時）で認証が未設定の場合も、うっかり無認証公開しないよう起動を拒否する。ローカル開発（ファイル保存・認証なし）は今までどおり。

認証なしの既定待受はループバックのみ（デフォルト `127.0.0.1:8080`）で、ネットワークから到達できる第三者に編集・削除させない。明示的に開く場合は `FQT_BIND_HOST=0.0.0.0` を設定する。

## 状態の保存（状態分離）

データの保存先は2通りある。

- **Postgres**（環境変数 `FQT_DATABASE_URL` を設定した場合。Neon の直接接続文字列を想定。プール接続が使えない理由は [operations.md](operations.md#デプロイcloud-run--neon) を参照）: 状態JSONを `app_state` テーブルの jsonb 1行に保存する。スキーマは goose のマイグレーション（`internal/server/migrations/`）で起動時に適用され、クエリは sqlc（`sqlc.yaml`、`go tool sqlc generate` で再生成）で生成する。保存のたびに置き換え前の状態が `state_history` テーブルへ退避される（直近200件）。サーバーは状態をメモリに保持して書き戻すが、バージョン列による楽観的ロックで、改訂切替中に新旧インスタンスが重なっても古い状態で上書きしない（競合した側は再読込して 409 を返す）。競合自体を避けるため、Cloud Run では最大インスタンス数1での運用を推奨する。
- **JSONファイル**（デフォルト。`data/quests.json`、環境変数 `FQT_DATA_FILE` で変更可）: ファイルが無ければ初期データで作成され、変更のたびに原子的に書き換えられる。壊れたファイルは上書きせず起動エラーになる。

状態JSONには、クエスト・名声合計・ゲーム内日付のほか、冪等キー付き作成の記録（`creationRecords`）、名声スナップショットの順序（`fameSeq`）、状態の世代（`generation`）が入る。エクスポート（`GET /api/export`）は手元バックアップ用で、インポート機能は無い（状態は DB／データファイルと履歴テーブルで守る）。

状態を jsonb 1行に置く理由と、将来正規化する条件は [ADR 0001](adr/0001-state-as-jsonb.md) に記録している。

## 同時実行の保護

保存と画面操作の競合は、次の仕組みの組み合わせで防ぐ（API 上の見え方は [api/openapi.yaml](../api/openapi.yaml) の各エンドポイントと競合応答（409）の説明を参照）。

- **楽観的ロック**: Postgres 保存はバージョン列で照合し、改訂切替中に新旧インスタンスが重なっても古い状態で上書きしない。競合した側は再読込して 409 を返す。競合自体を避けるため Cloud Run では最大インスタンス数1を推奨する。
- **状態の世代チェック**: API応答の `X-State-Generation` を変更系リクエストで送り返すと、現在の世代と違う場合（全データの置き換え前に開いた画面からの操作）は 409 になる。
- **作成の冪等キー**: `idempotencyKey` と作成台帳（`creationRecords`）で、結果不明の作成の再送が重複しない。
- **編集の `base` 照合**: 編集開始時点の値と比べ、同じフィールドが先に更新されていたら 409 にする。Web UI は変更フィールドだけを `base` 付きで送る。
- **名声の順序**: クエスト変更（編集PUT・PATCH・DELETE）と名声GET/PUTの応答に付く `X-Fame-Total` / `X-Fame-Delta` / `X-Fame-Seq` で、応答が逆順に届いても名声合計の表示が古い値へ巻き戻らない。完了の再送・二重送信でも名声ptは二重加算されない（サーバーが状態遷移から差分を計算する）。ヘッダー追加のみでクエスト本体のJSON形式は変えていないため、旧版の画面でも応答はそのまま読める。

## 名声ポイントの自動加算

クエストを完了にするとそのptが名声合計に自動加算され、完了以外へ戻す・失敗へ遷移する・完了済みクエストを削除すると減算される。完了済みクエストの `points` を編集すると名声合計は差分だけ動く。手動入力（`PUT /api/fame`）は修正用で、上書き後の自動加算はその値に積み上がる。
