#!/usr/bin/env bash
# deploy.yml の「Deploy candidate revision (no traffic)」ステップ本体。
# まずトラフィックなしの候補リビジョンとして出し、候補URLで
# 今回のリビジョン自体の応答を確認してから切り替える。
# 候補の確認に失敗すれば配信は旧リビジョンのまま変わらない。
#
# 入力（環境変数）: IMAGE, CLOUD_RUN_SERVICE, GCP_REGION, GCP_PROJECT_ID
# 出力: GITHUB_ENV に NEW_REVISION と CANDIDATE_URL、
#       リビジョン名・候補URL・ホスト名を ::add-mask:: でマスク。
#       候補を特定できなければ exit 1。
#
# set -e は GitHub Actions の既定シェル（shell未指定時は bash -e）と
# 同じ条件にするため。pipefail と -u は従来付いていないので付けない
# （パイプ前段の失敗や未設定の任意変数で挙動が変わってしまう）。
set -e

gcloud run deploy "$CLOUD_RUN_SERVICE" \
  --image "$IMAGE" \
  --region "$GCP_REGION" \
  --project "$GCP_PROJECT_ID" \
  --allow-unauthenticated \
  --min-instances 0 \
  --max-instances 1 \
  --no-traffic \
  --tag candidate \
  --quiet
JSON=$(gcloud run services describe "$CLOUD_RUN_SERVICE" \
  --region "$GCP_REGION" \
  --project "$GCP_PROJECT_ID" \
  --format=json)
NEW=$(printf '%s' "$JSON" | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"].get("latestCreatedRevisionName",""))')
CANDIDATE_URL=$(printf '%s' "$JSON" | python3 -c '
import json, sys
traffic = json.load(sys.stdin)["status"].get("traffic", [])
urls = [t["url"] for t in traffic if t.get("tag") == "candidate" and t.get("url")]
print(urls[0] if urls else "")
')
if [ -z "$NEW" ] || [ -z "$CANDIDATE_URL" ]; then
  echo "could not identify candidate revision"
  exit 1
fi
echo "::add-mask::$NEW"
echo "::add-mask::$CANDIDATE_URL"
HOST="${CANDIDATE_URL#https://}"
echo "::add-mask::$HOST"
echo "::add-mask::${HOST%%.*}"
echo "NEW_REVISION=$NEW" >> "$GITHUB_ENV"
echo "CANDIDATE_URL=$CANDIDATE_URL" >> "$GITHUB_ENV"
