#!/usr/bin/env bash
# deploy.yml の「Capture current revision and check pause annotation」
# ステップ本体。
# サービスURLはvarsに無く、プロジェクト番号を含むため個別値の
# マスクだけでは伏せられない。デプロイ出力にURLが出る前に、
# 既存サービスから取得してマスクしておく（取得失敗時は素通し）。
# あわせて、現在の配信リビジョン（ロールバック先）の記録と、
# 復元作業中を示す deploy-paused アノテーションの確認を行う。
#
# 入力（環境変数）: CLOUD_RUN_SERVICE, GCP_REGION, GCP_PROJECT_ID
# 出力: GITHUB_OUTPUT に deploy=true|false、
#       配信中リビジョンがあれば GITHUB_ENV に PREV_REVISION、
#       URL・ホスト名・リビジョン名を ::add-mask:: でマスク
#
# set -e は GitHub Actions の既定シェル（shell未指定時は bash -e）と
# 同じ条件にするため。pipefail と -u は従来付いていないので付けない
# （パイプ前段の失敗や未設定の任意変数で挙動が変わってしまう）。
set -e

JSON=$(gcloud run services describe "$CLOUD_RUN_SERVICE" \
  --region "$GCP_REGION" \
  --project "$GCP_PROJECT_ID" \
  --format=json)
URL=$(printf '%s' "$JSON" | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"].get("url",""))')
if [ -n "$URL" ]; then
  echo "::add-mask::$URL"
  HOST="${URL#https://}"
  echo "::add-mask::$HOST"
  echo "::add-mask::${HOST%%.*}"
fi
PREV=$(printf '%s' "$JSON" | python3 -c '
import json, sys
traffic = json.load(sys.stdin)["status"].get("traffic", [])
serving = [t for t in traffic if t.get("percent", 0) > 0]
serving.sort(key=lambda t: t["percent"], reverse=True)
print(serving[0]["revisionName"] if serving else "")
')
if [ -n "$PREV" ]; then
  echo "::add-mask::$PREV"
  echo "PREV_REVISION=$PREV" >> "$GITHUB_ENV"
fi
PAUSED=$(printf '%s' "$JSON" | python3 -c 'import json,sys; print(json.load(sys.stdin)["metadata"].get("annotations",{}).get("deploy-paused",""))')
if [ "$PAUSED" = "true" ]; then
  echo "deploy-paused annotation is set; skipping deploy"
  echo "deploy=false" >> "$GITHUB_OUTPUT"
else
  echo "deploy=true" >> "$GITHUB_OUTPUT"
fi
