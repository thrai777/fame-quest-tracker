import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

// E2Eテストはローカルモード（認証なし・ファイル保存）で
// Goサーバーを立て、ビルド済みフロントを Vite preview で
// 配信して、実ブラウザから主要フローを確認する。
// データファイルは一時ディレクトリに作るので、開発データや
// 本番データには触れない。毎回シード状態から始まる。
const apiPort = 18080
const webPort = 4173
const dataFile = join(mkdtempSync(join(tmpdir(), 'fqt-e2e-')), 'quests.json')

export default defineConfig({
  testDir: './e2e',
  // サーバーの状態（クエスト・名声・日付）をテスト間で共有する
  // ため直列実行にする
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: `http://127.0.0.1:${webPort}`,
    trace: 'on-first-retry',
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
  webServer: [
    {
      // Go APIサーバー（ローカルモード）。既存サーバーを再利用
      // するとシード状態で始まらないため、常に新規起動する
      command: 'go run ./cmd/server',
      cwd: '..',
      env: {
        PORT: String(apiPort),
        FQT_DATA_FILE: dataFile,
      },
      url: `http://127.0.0.1:${apiPort}/health`,
      reuseExistingServer: false,
      timeout: 120_000,
    },
    {
      command: `npm run build && npm run preview -- --host 127.0.0.1 --port ${webPort} --strictPort`,
      env: {
        FQT_API_ORIGIN: `http://127.0.0.1:${apiPort}`,
      },
      url: `http://127.0.0.1:${webPort}`,
      reuseExistingServer: false,
      timeout: 180_000,
    },
  ],
})
