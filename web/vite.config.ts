import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

declare const process: { env: Record<string, string | undefined> }

// Where `npm run dev` sends /api and /ws: a local backend, or the demo stack
// (docker-compose.demo.yml). Override with KUBETIDE_API=http://host:port.
const api = process.env.KUBETIDE_API ?? 'http://localhost:8080'

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': api,
      '/ws': {
        target: api.replace(/^http/, 'ws'),
        ws: true,
      },
    },
  },
  build: {
    outDir: '../dist',
    emptyOutDir: true,
  },
})
