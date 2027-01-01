# ADR（Architecture Decision Records）

主要な技術選定の理由を記録します。いずれも既に採用済みの構成についての記録で、接続先の具体情報（接続文字列・ホスト名・公開URL・プロジェクト番号・リージョン名）は書きません。

| 番号 | タイトル | 状態 |
|---|---|---|
| [0001](0001-state-as-jsonb.md) | 状態を jsonb 1行に保存する（将来はユーザー別JSONB、正規化は条件付き） | 採用 |
| [0002](0002-go-react-embedded-frontend.md) | Go API + React/TypeScript フロントを1バイナリに同梱する | 採用 |
| [0003](0003-google-login-single-account.md) | Googleログインで許可アカウント1つだけに絞る | 採用 |
| [0004](0004-auto-deploy-safety.md) | main マージで自動デプロイし、候補確認と自動切戻しで守る | 採用 |
