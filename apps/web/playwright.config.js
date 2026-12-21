import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  use: {
    baseURL: 'http://127.0.0.1:15873',
    channel: process.env.PW_CHANNEL || undefined,
  },
  webServer: {
    command: 'npm run dev -- --host 127.0.0.1 --port 15873 --strictPort',
    url: 'http://127.0.0.1:15873',
  },
})
