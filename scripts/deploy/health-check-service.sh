#!/usr/bin/env bash
# deploy.yml の「Health check service」ステップ本体。
# トラフィック切替後に、サービスURLの /health を確認する。
# URLはプロジェクト番号を含むため、取得直後にマスクする。
#
# 入力（環境変数）: CLOUD_RUN_SERVICE, GCP_REGION, GCP_PROJECT_ID
# 出力: URLを ::add-mask:: でマスク。成功で exit 0、
#       15回失敗したら exit 1
#
# set -e は GitHub Actions の既定シェル（shell未指定時は bash -e）と
# 同じ条件にするため。pipefail と -u は従来付いていないので付けない
# （パイプ前段の失敗や未設定の任意変数で挙動が変わってしまう）。
set -e

URL=$(gcloud run services describe "$CLOUD_RUN_SERVICE" \
  --region "$GCP_REGION" \
  --project "$GCP_PROJECT_ID" \
  --format='value(status.url)')
echo "::add-mask::$URL"
for _ in $(seq 1 15); do
  if curl -fs "$URL/health" > /dev/null; then
    echo "health check OK"
    exit 0
  fi
  sleep 2
done
echo "health check failed"
exit 1
