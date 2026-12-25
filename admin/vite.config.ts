import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'

export default defineConfig({
  base: './',
  resolve: { alias: { '@': import.meta.dirname + '/src' } },
  plugins: [react(), tailwind()],
  build: { outDir: 'assets/dist', emptyOutDir: true, assetsInlineLimit: 0 },
})
