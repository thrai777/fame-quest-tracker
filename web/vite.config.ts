import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// APIサーバーの向き先。E2Eテストでは別ポートのGoサーバーへ
// 向けるため環境変数で差し替えられるようにする
const apiOrigin = process.env.FQT_API_ORIGIN ?? 'http://localhost:8080'
const proxy = {
  '/api': apiOrigin,
  '/health': apiOrigin,
  '/auth': apiOrigin,
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    // 開発時は Go API (localhost:8080) へプロキシする
    proxy,
  },
  preview: {
    // E2Eテストはビルド済みフロントを preview で配信する
    proxy,
  },
})
