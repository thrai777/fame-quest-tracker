package api

// types.gen.go は api/openapi.yaml から oapi-codegen で生成する
// （設定は api/oapi-codegen.yaml、型のみ）。手で編集しないこと。
// 再生成はリポジトリ直下で `mise run generate:api`（両側）。
// output パスがカレントディレクトリ相対のため、ルートへ移動して実行する。
//
//go:generate sh -c "cd ../.. && go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml"
