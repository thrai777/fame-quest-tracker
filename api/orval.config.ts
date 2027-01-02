// api/openapi.yaml から TypeScript 型（web/src/api/schema.ts）を生成する。
// 生成ツールに orval を使うのは、openapi-typescript / @hey-api/openapi-ts が
// TypeScript 5 系のコンパイラ API に依存し、TypeScript 7 では生成が
// 実行時エラーになるため（2027-01-02 確認）。orval は TypeScript 7 の
// まま生成できる。fetch クライアント関数も生成されるが、アプリ側は
// 型だけを使い、fetch ラッパーは web/src/api.ts の手書きを維持する。
export default {
  api: {
    input: './openapi.yaml',
    output: {
      mode: 'single',
      target: '../web/src/api/schema.ts',
      client: 'fetch',
    },
  },
}
