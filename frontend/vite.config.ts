import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    rollupOptions: {
      output: {
        // Anonymous hashed chunk names — NEVER expose admin view names like OpsCardsView or OpsLoginView!
        entryFileNames: 'assets/s-[hash].js',
        chunkFileNames: (chunkInfo) =>
          chunkInfo.name === 'vendor' ? 'assets/v-[hash].js' : 'assets/s-[hash].js',
        assetFileNames: 'assets/a-[hash][extname]',
        manualChunks: {
          vendor: ['vue', 'vue-router'],
        },
      },
    },
  },
})
