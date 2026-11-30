import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'

// `npm run dev` proxies the API to a running musicboxd, e.g.
//   MUSICBOX_API=http://127.0.0.1:8080 npm run dev
export default defineConfig({
  plugins: [svelte()],
  server: {
    host: true,
    proxy: { '/api': { target: process.env.MUSICBOX_API || 'http://127.0.0.1:8080', changeOrigin: true } },
  },
  build: { target: 'es2020', assetsInlineLimit: 0 },
})
