import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// dev 代理：/api → bianque 服务（standalone 默认 8900；cluster 指向 leader 副本或 LB）
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8900',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
  },
});
