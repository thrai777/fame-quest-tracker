# 運用（デプロイ・復元・切戻し）

fame-quest-tracker のデプロイ、バックアップからの復元、切戻し（ロールバック）の手順と、開発・運用のルールをまとめます。構成と認証の前提は [architecture.md](architecture.md)、API の詳細は [api/openapi.yaml](../api/openapi.yaml) を参照してください。

接続先情報（接続文字列・ホスト名・公開URL・プロジェクト番号・リージョン名）はこのドキュメントにも書かない。接続先は GitHub Actions の variables 等、リポジトリ外で渡す。

## デプロイ（Cloud Run + Neon）

フロントエンドはDockerビルド時にGoバイナリへ同梱される（`go:embed`）ので、イメージ1つで完結する。

```bash
docker build -t fame-quest-tracker .
```

Cloud Run の想定設定: min-instances 0、**max-instances 1**、未認証アクセス許可（アプリ側のGoogleログインで守る）。環境変数は `FQT_DATABASE_URL` と認証4点（[architecture.md](architecture.md#認証googleログイン) 参照）で、シークレット類は Secret Manager 経由が望ましい。

Neon の接続文字列は**プール用ではなく直接接続**（ホスト名に `-pooler` が付かない方）を使うこと。プール接続（PgBouncer のトランザクションモード）では pgx の prepared statement が衝突して起動に失敗する（`prepared statement name is already in use`）。`default_query_exec_mode=simple_protocol` で回避すると今度は jsonb カラムへの `[]byte` 投入が bytea リテラル化されて壊れるため、現状は直接接続が前提。接続プールは最大2本なので直接接続で問題ない。状態はメモリ保持＋保存時のみ書き込む作りなので、DBとの往復遅延の影響はほぼない。

デプロイは自動化されている。`main` へのマージ（push）でCI（go / web / docker / e2e）が成功すると、GitHub Actions（`.github/workflows/deploy.yml`、複雑なシェル処理は `scripts/deploy/` のスクリプト）がイメージをビルドしてArtifact Registryへpushする。PRのCI成功ではデプロイされず、対象コミットが現在の `main` と一致しない場合（古いコミットの遅延実行）もスキップされる。Cloud Runへはまずトラフィックなしの候補リビジョンとして出し、候補URLで今回のリビジョンの `/health` を確認してからトラフィックを切り替える。確認に失敗した場合は切り替えを行わず、切り替え後の確認に失敗した場合は前のリビジョンへ自動で戻す。GCPへの認証はWorkload Identity Federation（鍵ファイルなし、このリポジトリの `main` ブランチからのみ許可）で、接続先（プロジェクト・リージョン・サービス名等）はリポジトリに書かずGitHub Actionsのvariablesで渡す。公開リポジトリのため実行ログも公開されるので、接続先を特定できる値はログでマスクしている。イメージタグはコミットSHAで、Artifact Registryの古いイメージは自動削除ポリシーで掃除される。手動ロールバックは、Cloud Runのトラフィックを前のリビジョンへ戻すか、問題のコミットをrevertして再マージする。自動デプロイを止めたいときはvariablesの `DEPLOY_PAUSED=true` とサービスのアノテーション `deploy-paused=true` を使う（下記の復元手順を参照）。

つまり **main へのマージ＝本番リリース** なので、マージ前にCIが全て通っていることを確認する。

## バックアップからの復元

バックアップから復元するときは、サーバーがメモリに保持している旧状態で上書きされないよう、次の順序で行う。

1. 自動デプロイを止める。GitHub Actionsのvariablesに `DEPLOY_PAUSED=true` を設定し（新規のデプロイジョブが起動しなくなる）、あわせてCloud Runサービスにアノテーション `deploy-paused=true` を付ける（`gcloud run services update <サービス名> --update-annotations deploy-paused=true`。既に実行中のデプロイジョブも、デプロイ直前の確認で止まる）。実行中のDeployワークフローが無いことも確認する
2. 全サーバーを停止する（Cloud Run ならトラフィックを止めるか、インスタンスが残らないようにする。稼働中に保存先だけを書き換えても、サーバーはメモリ内の旧状態を返し続け、次の保存で復元内容を上書きする）
3. 保存先を復元する（Postgres なら `app_state` の `state` を書き換え、`version` も進める。JSONファイルならファイルを置き換える）。あわせて、状態JSONの `generation` を復元前と違う値にしておくと、復元前に開いていた画面からの変更が 409 で弾かれる
4. サーバーを起動し、一覧と名声合計が復元内容になっていることを確認する
5. 自動デプロイを再開する（`DEPLOY_PAUSED` を削除し、アノテーションも `--remove-annotations deploy-paused` で外す）

## 切戻し（ロールバック）

- 自動デプロイでは、候補リビジョンの `/health` 確認に失敗した場合はトラフィックを切り替えず、切り替え後の確認に失敗した場合は前のリビジョンへ自動で戻す。
- 手動ロールバックは、Cloud Runのトラフィックを前のリビジョンへ戻すか、問題のコミットをrevertして再マージする。
- 状態JSONの互換性に注意する。冪等キー付き作成の記録（`creationRecords`）と名声スナップショットの順序（`fameSeq`）が状態JSONに入るため、これらが書かれた後に各フィールド対応前の旧版へ切り戻すと、旧版は未知フィールドとして状態を読めない。切り戻す場合は先にそれらの無い状態へ復元すること（復元手順は上記）。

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

CI（`.github/workflows/ci.yml`）は go / web / docker / e2e の4ジョブで、変更内容に応じて同じ確認をローカルでも回す。生成物の差分チェックも CI に入っており、go ジョブが sqlc 生成（`internal/server/db`）と OpenAPI の Go 型（`internal/api`、`mise run generate:api:go`）、web ジョブが OpenAPI の TypeScript 型（`web/src/api`、`mise run generate:api:ts`）を再生成して、コミット済み生成物とずれていると失敗する。

## 開発ルール

- 画面（UI）を変更するPRでは、変更が分かるスクリーンショットをPR本文に貼る。撮影はPlaywrightのE2E環境等でローカル起動し、シードデータの画面で行う（個人情報や接続先情報が写り込まないようにする）
- スクリーンショットの貼り付けは `gh pr create/edit --attach './shot.png#説明'` を使う（gh 2.99.0以降）。画像はGitHubのuser-attachmentsにアップロードされるため、画像ファイルをリポジトリにコミットしない

## 依存関係の更新ルール

- 依存関係の更新は週次（月曜朝、Asia/Tokyo）でボットが PR を作成する。役割分担は、Dependabot（`.github/dependabot.yml`）が Go モジュール / npm / GitHub Actions、Renovate（`renovate.json`）が `mise.toml` のツールピン（Go / Node / golangci-lint）と Dockerfile のベースイメージ（ツールチェーンとしてまとめて上げる）
- 自動マージはボット（Dependabot / Renovate）の PR だけに限定する。patch/minor は CI の全ジョブ（go / web / docker / e2e / deps。ブランチ保護の必須チェック）が通れば自動マージされ、main へのマージで自動デプロイまで進む（Dependabot の自動マージでは push で CI が起動しないため、マージ後に CI を明示起動してデプロイへつなげる）。major は自動マージせず、手動で確認して取り込む。peer 依存の衝突は deps ジョブ（web / api 両方の `npm ci` と `npm ls --all`）で検出する
- 人間の PR は自動マージの対象外で、従来どおり手動マージ
- セキュリティ更新（vulnerability alerts）はスケジュールを待たずに PR が作成される
