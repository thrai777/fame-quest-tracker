import { defineConfig } from 'vitest/config'

// ユニットテストは純粋ロジック（計算・ヘッダー解釈）が対象で
// DOMは不要なため node 環境で実行する。画面の流れは Playwright
// E2E（e2e/）が担う。
export default defineConfig({
  test: {
    environment: 'node',
    include: ['src/**/*.test.ts'],
  },
})
