import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import tailwindcss from '@tailwindcss/vite'
import path from 'path'

// https://vite.dev/config/
export default defineConfig({
  plugins: [tailwindcss(), svelte()],
  resolve: {
    alias: {
      $lib: path.resolve('./src/lib'),
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    rollupOptions: {
      output: {
        manualChunks: {
          charts: ['chart.js', 'chartjs-adapter-date-fns'],
          qrcode: ['qrcode'],
        },
      },
    },
  },
  server: {
    proxy: {
      '/api': 'http://localhost:3142',
      '/events': 'http://localhost:3142',
      '/auth': 'http://localhost:3142',
    },
  },
})
