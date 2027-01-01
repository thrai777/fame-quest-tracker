# fame-quest-tracker

『ファイアーエムブレム 万紫千紅』の「人助け」クエストと名声ポイントを管理する、個人用のWebアプリです。

名声レベルは周回に引き継がれないため、ルートごとに「期日までに・あと何ポイント必要か」を把握するのが地味に大変です。このアプリはその管理を肩代わりします。

## 機能（予定）

- クエスト一覧：名前・名声pt・ゲーム内期日・状態（未受注／進行中／完了／失敗）
- 納品系クエストの進捗カウンタ（例：野菜 16/30）
- 名声レベル計算：現在のptから現在レベルと次レベルまでの残りptを表示。クエストを完了すると名声ptが自動で加算され、完了を取り消すと減算される（手動入力での修正も可能）
- 期日アラート：現在のゲーム内日付（ヘッダーで手入力・保存）から期日までの残り日数を出し、危ない順に並び替えて色分け（1か月＝30日で計算）
- データの保存とJSONエクスポート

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

# APIサーバー起動（デフォルト 127.0.0.1:8080。認証なしの既定待受はループバックのみで、ネットワークから到達できる第三者に編集・削除させない。明示的に開く場合は FQT_BIND_HOST=0.0.0.0）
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
| POST | `/api/quests` | クエスト追加（ボディ: `{"name": "永遠の愛の花束", "points": 130, "route": "カイ編", "deadline": "9/1", "note": "リナリアが必要"}`、納品は `"delivery": {"item": "野菜", "required": 30}`。`name` のみ必須で、id はサーバーが生成し、状態は未受注で始まる。201 で作成したクエストを返す。任意の `idempotencyKey` を付けると id がキーから導出され、結果不明の作成を同じキー・同じ内容で再送しても重複せず、既存クエストが 200 で返る。同じキーで内容が違う場合は 409。作成内容は台帳に記録されるため、作成後に編集されていても再送は一致し、削除後の再送は復活せず 409 になる） |
| PUT | `/api/quests/{id}` | クエストの編集。指定したフィールドだけが書き換わる（ボディ例: `{"name": "永遠の愛の花束", "points": 130, "route": "カイ編", "deadline": "9/1", "note": "リナリアが必要", "delivery": {"item": "野菜", "required": 30}}`。検証は追加と同じで、`deadline` の空文字は期日クリア、`delivery: null` は納品削除。納品を編集しても集めた個数は保持され、新しい必要数でクランプされる）。任意の `base` に編集開始時点の値を付けると、同じフィールドが先に更新されていた場合に 409 になる（Web UI は変更フィールドだけを base 付きで送る）。完了済みクエストの `points` を編集すると名声合計が差分だけ動く。存在しない id は 404 |
| PATCH | `/api/quests/{id}` | 状態・納品個数の変更（`{"status": "completed"}`、`{"collected": 17}`、差分 `{"collectedDelta": 1}`）。完了にするとクエストのptが名声合計に自動加算され、完了以外へ戻すと減算される（失敗への遷移では加算されない。同じ完了の再送・二重送信では二重加算されない）。存在しない id は 404 |
| POST | `/api/quests/{id}/collected-delta` | 納品個数の差分変更（ボディ: `{"delta": 1, "item": "野菜"}`）。`item` は表示していた納品物で、別画面で品目が変わっていたら 409 になる（旧品目への操作が新品目に適用されない） |
| DELETE | `/api/quests/{id}` | クエストの削除。削除したクエストを 200 で返す。完了済みクエストを削除すると、そのptが名声合計から減算される（完了取消と一貫）。存在しない id は 404 |
| GET | `/api/fame` | 名声合計ptの取得 |
| PUT | `/api/fame` | 名声合計ptの手動設定（ボディ: `{"total": 4870}`）。自動加算とずれたときの修正用で、上書き後の自動加算はその値に積み上がる |
| GET | `/api/date` | 現在のゲーム内日付の取得 |
| PUT | `/api/date` | 現在のゲーム内日付の設定（ボディ: `{"date": "7/29"}`、空文字でクリア） |
| GET | `/api/export` | 全データ（名声合計＋クエスト）のJSONダウンロード |

データの保存先は2通りある。

- **Postgres**（環境変数 `FQT_DATABASE_URL` を設定した場合。Neon の直接接続文字列を想定。プール接続が使えない理由は「デプロイ」節を参照）: 状態JSONを `app_state` テーブルの jsonb 1行に保存する。スキーマは goose のマイグレーション（`internal/server/migrations/`）で起動時に適用され、クエリは sqlc（`sqlc.yaml`、`go tool sqlc generate` で再生成）で生成する。保存のたびに置き換え前の状態が `state_history` テーブルへ退避される（直近200件）。サーバーは状態をメモリに保持して書き戻すが、バージョン列による楽観的ロックで、改訂切替中に新旧インスタンスが重なっても古い状態で上書きしない（競合した側は再読込して 409 を返す）。競合自体を避けるため、Cloud Run では最大インスタンス数1での運用を推奨する。
- **JSONファイル**（デフォルト。`data/quests.json`、環境変数 `FQT_DATA_FILE` で変更可）: ファイルが無ければ初期データで作成され、変更のたびに原子的に書き換えられる。壊れたファイルは上書きせず起動エラーになる。

エクスポートは手元バックアップ用で、インポート機能は無い（状態は DB／データファイルと履歴テーブルで守る）。

冪等キー付き作成の記録（`creationRecords`）と名声スナップショットの順序（`fameSeq`）が状態JSONに入るため、これらが書かれた後に各フィールド対応前の旧版へ切り戻すと、旧版は未知フィールドとして状態を読めない。切り戻す場合は先にそれらの無い状態へ復元すること。

バックアップから復元するときは、サーバーがメモリに保持している旧状態で上書きされないよう、次の順序で行う。

1. 自動デプロイを止める。GitHub Actionsのvariablesに `DEPLOY_PAUSED=true` を設定し（新規のデプロイジョブが起動しなくなる）、あわせてCloud Runサービスにアノテーション `deploy-paused=true` を付ける（`gcloud run services update <サービス名> --update-annotations deploy-paused=true`。既に実行中のデプロイジョブも、デプロイ直前の確認で止まる）。実行中のDeployワークフローが無いことも確認する
2. 全サーバーを停止する（Cloud Run ならトラフィックを止めるか、インスタンスが残らないようにする。稼働中に保存先だけを書き換えても、サーバーはメモリ内の旧状態を返し続け、次の保存で復元内容を上書きする）
3. 保存先を復元する（Postgres なら `app_state` の `state` を書き換え、`version` も進める。JSONファイルならファイルを置き換える）。あわせて、状態JSONの `generation` を復元前と違う値にしておくと、復元前に開いていた画面からの変更が 409 で弾かれる
4. サーバーを起動し、一覧と名声合計が復元内容になっていることを確認する
5. 自動デプロイを再開する（`DEPLOY_PAUSED` を削除し、アノテーションも `--remove-annotations deploy-paused` で外す）

クエストの変更（編集PUT・PATCH・DELETE）の応答には、変更後の名声合計 `X-Fame-Total`、その変更で動いた分 `X-Fame-Delta`、名声スナップショットの順序 `X-Fame-Seq` のヘッダーが付く（名声が動かない変更では差分0）。`GET /api/fame` と `PUT /api/fame` の応答にも `X-Fame-Seq` が付き、Web UI は応答が逆順に届いても古い合計で表示を巻き戻さない。クエスト本体のJSON形式は変えていないため、旧版の画面でも応答はそのまま読める。名声合計と1クエストのポイントには上限（10億）があり、超える入力・自動加算は 400 で拒否される。

API応答には状態の世代 `X-State-Generation` ヘッダーが付く。変更系リクエスト（クエスト追加・編集PUT・PATCH・DELETE・名声／日付PUT等）でこのヘッダーを送ると、現在の世代と違う場合（全データの置き換え前に開いた画面からの操作）は 409 になる。Web UI は自動で送る。ヘッダーを付けない curl 等の呼び出しは従来どおり通る。

クエスト追加・編集・PATCH・PUT（名声合計／ゲーム内日付）等はボディ上限 4KB（末尾の空白も含めて判定）。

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

## デプロイ（Cloud Run + Neon）

フロントエンドはDockerビルド時にGoバイナリへ同梱される（`go:embed`）ので、イメージ1つで完結する。

```bash
docker build -t fame-quest-tracker .
```

Cloud Run の想定設定: min-instances 0、**max-instances 1**、未認証アクセス許可（アプリ側のGoogleログインで守る）。環境変数は `FQT_DATABASE_URL` と上記の認証4点で、シークレット類は Secret Manager 経由が望ましい。

Neon の接続文字列は**プール用ではなく直接接続**（ホスト名に `-pooler` が付かない方）を使うこと。プール接続（PgBouncer のトランザクションモード）では pgx の prepared statement が衝突して起動に失敗する（`prepared statement name is already in use`）。`default_query_exec_mode=simple_protocol` で回避すると今度は jsonb カラムへの `[]byte` 投入が bytea リテラル化されて壊れるため、現状は直接接続が前提。接続プールは最大2本なので直接接続で問題ない。状態はメモリ保持＋保存時のみ書き込む作りなので、DBとの往復遅延の影響はほぼない。

デプロイは自動化されている。`main` へのマージ（push）でCI（go / web / docker / e2e）が成功すると、GitHub Actions（`.github/workflows/deploy.yml`、複雑なシェル処理は `scripts/deploy/` のスクリプト）がイメージをビルドしてArtifact Registryへpushする。PRのCI成功ではデプロイされず、対象コミットが現在の `main` と一致しない場合（古いコミットの遅延実行）もスキップされる。Cloud Runへはまずトラフィックなしの候補リビジョンとして出し、候補URLで今回のリビジョンの `/health` を確認してからトラフィックを切り替える。確認に失敗した場合は切り替えを行わず、切り替え後の確認に失敗した場合は前のリビジョンへ自動で戻す。GCPへの認証はWorkload Identity Federation（鍵ファイルなし、このリポジトリの `main` ブランチからのみ許可）で、接続先（プロジェクト・リージョン・サービス名等）はリポジトリに書かずGitHub Actionsのvariablesで渡す。公開リポジトリのため実行ログも公開されるので、接続先を特定できる値はログでマスクしている。イメージタグはコミットSHAで、Artifact Registryの古いイメージは自動削除ポリシーで掃除される。手動ロールバックは、Cloud Runのトラフィックを前のリビジョンへ戻すか、問題のコミットをrevertして再マージする。自動デプロイを止めたいときはvariablesの `DEPLOY_PAUSED=true` とサービスのアノテーション `deploy-paused=true` を使う（復元手順を参照）。

## テスト

```bash
go vet ./...
go test -race ./...
```

フロントエンドのユニットテスト（Vitest）は、純粋ロジックの境界値を確認します。対象は名声レベル・進捗計算（`web/src/fame.ts`、閾値ちょうど・上限Lv12・0pt）、期日アラート判定（`web/src/date.ts`、期限切れ・当日・7日以内・月またぎ、1か月=30日近似）、API応答ヘッダーの解釈（`web/src/api.ts`、`X-Fame-Total` / `X-Fame-Delta` / `X-Fame-Seq`、安全整数チェック、不正値・空ヘッダーの扱い）です。DOM不要のためnode環境で実行し、CIのwebジョブでも回します。画面の流れは下のE2Eが担い、ユニットテストは計算の正確さに絞ります。

```bash
cd web
npm ci
npm test          # vitest run
npm run test:watch
```

E2Eテスト（Playwright）は、ローカルモード（認証なし・ファイル保存）のGoサーバーとビルド済みフロントを自動起動し、実ブラウザで主要フロー（一覧表示、クエスト追加、状態変更、名声の自動加算・取消、名声入力、納品カウンタ、期日アラート、クエスト編集・削除）を確認します。データファイルは一時ディレクトリに作るため開発データには触れません（ポート18080と4173を使います）。起動時にDB・認証関連の環境変数を明示的に無効化し、Goサーバーの待受もループバックに限定する（`FQT_BIND_HOST=127.0.0.1`）ため、親環境に本番設定が残っていても実DBには接続しません。

```bash
cd web
npm ci
npx playwright install chromium   # 初回のみ
npm run test:e2e
```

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

## 開発ルール

- 画面（UI）を変更するPRでは、変更が分かるスクリーンショットをPR本文に貼る。撮影はPlaywrightのE2E環境等でローカル起動し、シードデータの画面で行う（個人情報や接続先情報が写り込まないようにする）
- スクリーンショットの貼り付けは `gh pr create/edit --attach './shot.png#説明'` を使う（gh 2.99.0以降）。画像はGitHubのuser-attachmentsにアップロードされるため、画像ファイルをリポジトリにコミットしない

## 依存関係の更新ルール

- 依存関係の更新は週次（月曜朝、Asia/Tokyo）でボットが PR を作成する。役割分担は、Dependabot（`.github/dependabot.yml`）が Go モジュール / npm / GitHub Actions、Renovate（`renovate.json`）が `mise.toml` のツールピン（Go / Node / golangci-lint）と Dockerfile のベースイメージ（ツールチェーンとしてまとめて上げる）
- 自動マージはボット（Dependabot / Renovate）の PR だけに限定する。patch/minor は CI が通れば自動マージされ、main へのマージで自動デプロイまで進む（Dependabot の自動マージでは push で CI が起動しないため、マージ後に CI を明示起動してデプロイへつなげる）。major は自動マージせず、手動で確認して取り込む
- 人間の PR は自動マージの対象外で、従来どおり手動マージ
- セキュリティ更新（vulnerability alerts）はスケジュールを待たずに PR が作成される

## ライセンス

MIT
