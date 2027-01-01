#!/usr/bin/env bash
# deploy.yml の「Health check candidate revision」ステップ本体。
# トラフィック切替前に、候補リビジョン自体の /health を確認する。
#
# 入力（環境変数）: CANDIDATE_URL（前ステップが GITHUB_ENV で設定）
# 出力: 成功で exit 0、15回失敗したら exit 1
#
# set -e は GitHub Actions の既定シェル（shell未指定時は bash -e）と
# 同じ条件にするため。pipefail と -u は従来付いていないので付けない
# （パイプ前段の失敗や未設定の任意変数で挙動が変わってしまう）。
set -e

for _ in $(seq 1 15); do
  if curl -fs "$CANDIDATE_URL/health" > /dev/null; then
    echo "candidate health check OK"
    exit 0
  fi
  sleep 2
done
echo "candidate health check failed"
exit 1
