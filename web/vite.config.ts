import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// dev 代理：/api → bianque 服务（standalone 默认 8900；cluster 指向 leader 副本或 LB）
export default defineConfig({
  plugins: [react()],
  test: {
    // 全量并发负载假红治理（批一百四十四/一百六十九/二百四十八）：56 文件 jsdom 全开时
    // 慢渲染超 5s 缺省超时——失败清单逐轮漂移、隔离单跑全绿=纯时序假红。只放宽渲染
    // 等待窗口，断言失败语义不变（真实回归照样红）。
    testTimeout: 15000,
    // ⭐⭐ worker 上限**放配置里，不放 CLI**（批次四百六十实弹）：
    // Makefile 当时写的是 `pnpm test -- --maxWorkers 4`，但 **pnpm 不转发这个参数给
    // vitest**（实测：`pnpm test -- <文件路径>` 不过滤文件 ⇒ 参数根本没到 vitest）
    // ⇒ vitest 按缺省「每文件一个 worker」起 113 个 worker ⇒ 负载压垮 jsdom ⇒
    // 4 个文件渲染超时假红（而 `npx vitest run --maxWorkers 4` 全绿 113/834，110s）。
    //
    // ⇒ **这与批二百四十八「CLI 传参不达 vitest ⇒ testTimeout 挪进 vite.config」同源**：
    // 参数经 CLI 转发不可靠 ⇒ 判据必须落在**配置/代码**上，而不是命令行。
    // （批二百四十八只挪了 testTimeout，漏了 maxWorkers ⇒ 假红一直在。）
    maxWorkers: 4,
  },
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
    // 依赖分包：单块 1.6MB+ 拆为可长缓存的 vendor 块（优化点：重复访问只拉业务代码；
    // antd 独立成块避免业务小改动导致整包失效）。函数式排除 css-in-js 的动态依赖切分歧义。
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes('node_modules')) return undefined;
          if (id.includes('antd') || id.includes('@ant-design') || id.includes('rc-')) return 'antd-vendor';
          // markdown 生态独立成块：经 ReportCard 的动态 import 按需加载（首屏不下载）。
          // （批次一百六十六实证：勿把 @ant-design/x-markdown 及其 deps 再往这里分流——
          // rehype-highlight/clsx 等共享件驻 vendor，已拆出 vendor⇄markdown-vendor
          // 双向 chunk 环，模块初始化序炸成白屏；x-markdown 随 antd-vendor 急加载，
          // React.lazy 边界退化为无op，增量实测 ~24KB 可接受。）
          if (/react-markdown|remark|unified|micromark|mdast|hast|unist|vfile|bail|trough|zwitch|character-entit|property-information|space-separated|comma-separated|html-url-attributes/.test(id)) return 'markdown-vendor';
          // react 系按包路径精确匹配（宽泛 includes 会把 react-is 等散件拉进 react-vendor 造成环）
          if (/[\\/]node_modules[\\/](react|react-dom|react-is|scheduler|use-sync-external-store)[\\/]/.test(id)) return 'react-vendor';
          return 'vendor';
        },
      },
    },
  },
});
