#!/usr/bin/env bash
# deploy.yml の「Re-verify freshness and pause state before deploy」
# ステップ本体。
# ビルド中にmainが進んだ／復元作業が始まった場合に備え、
# デプロイ直前にもう一度鮮度と停止条件を確認する。
#
# 入力（環境変数）: TARGET_SHA, REPOSITORY（owner/name）,
#                   CLOUD_RUN_SERVICE, GCP_REGION, GCP_PROJECT_ID
# 出力: GITHUB_OUTPUT に deploy=true|false
#
# set -e は GitHub Actions の既定シェル（shell未指定時は bash -e）と
# 同じ条件にするため。pipefail と -u は従来付いていないので付けない
# （パイプ前段の失敗や未設定の任意変数で挙動が変わってしまう）。
set -e

MAIN_SHA=$(git ls-remote "https://github.com/${REPOSITORY}.git" refs/heads/main | cut -f1)
if [ "$MAIN_SHA" != "$TARGET_SHA" ]; then
  echo "main has moved during build; skipping stale deploy"
  echo "deploy=false" >> "$GITHUB_OUTPUT"
  exit 0
fi
PAUSED=$(gcloud run services describe "$CLOUD_RUN_SERVICE" \
  --region "$GCP_REGION" \
  --project "$GCP_PROJECT_ID" \
  --format=json 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)["metadata"].get("annotations",{}).get("deploy-paused",""))' || true)
if [ "$PAUSED" = "true" ]; then
  echo "deploy-paused annotation is set; skipping deploy"
  echo "deploy=false" >> "$GITHUB_OUTPUT"
  exit 0
fi
echo "deploy=true" >> "$GITHUB_OUTPUT"
