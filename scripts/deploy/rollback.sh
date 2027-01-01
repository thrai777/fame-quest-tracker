#!/usr/bin/env bash
# deploy.yml の「Roll back on failure」ステップ本体
# （if: failure() && steps.predeploy.outputs.deploy == 'true'）。
# 切り替え後の確認に失敗したら前リビジョンへ配信を戻す。
# 候補確認の段階で失敗した場合は配信が変わっていないので、
# 候補タグの掃除だけ行う。
#
# 入力（環境変数）: CLOUD_RUN_SERVICE, GCP_REGION, GCP_PROJECT_ID,
#                   TRAFFIC_SHIFTED / PREV_REVISION
#                   （前ステップが GITHUB_ENV で設定。未設定のこともある）
#
# set -e は GitHub Actions の既定シェル（shell未指定時は bash -e）と
# 同じ条件にするため。pipefail は従来付いていないので付けない。
# -u も付けない。TRAFFIC_SHIFTED / PREV_REVISION は未設定のまま
# このステップに来ることがあり、従来は空として扱われていた。
set -e

if [ "$TRAFFIC_SHIFTED" = "true" ] && [ -n "$PREV_REVISION" ]; then
  echo "rolling back traffic to previous revision"
  gcloud run services update-traffic "$CLOUD_RUN_SERVICE" \
    --region "$GCP_REGION" \
    --project "$GCP_PROJECT_ID" \
    --to-revisions "$PREV_REVISION=100" \
    --quiet || true
fi
gcloud run services update-traffic "$CLOUD_RUN_SERVICE" \
  --region "$GCP_REGION" \
  --project "$GCP_PROJECT_ID" \
  --remove-tags candidate \
  --quiet || true
