import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';
import { fileURLToPath } from 'node:url';
import { chunkForModule } from './src/utils/chunking';

// root 钉死在本配置文件所在目录（= web/）：vite 的 root 缺省取 process.cwd() ⇒
// 从仓库根跑 vitest 时 root 会变成仓库根 ⇒ 测试范围被静默放大（批次五百五十六收官
// 实弹：扫到 .gomodcache-mavis/** 里第三方模块自带的 *.spec.js/*.test.js ⇒ 一堆假失败）。
// ⇒ 钉死 root 后，**从哪个目录跑**，测试范围都是 web/src。

// dev 代理：/api → bianque 服务（standalone 默认 8900；cluster 指向 leader 副本或 LB）
export default defineConfig({
  root: fileURLToPath(new URL('.', import.meta.url)),
  plugins: [react()],
  test: {
    // ⚠️ **判定面钉死**（批次五百五十六收官实弹）：vitest 的 root 由「cwd 找到的配置文件」
    //   决定 ⇒ root 一旦不是 web/，默认 include 会变成**全仓扫描**，把仓库里第三方模块
    //   自带的 *.spec.js/*.test.js（.gomodcache-mavis/** 里 thrift/grpc-gateway 的那些，
    //   依赖 QUnit/tape/swagger-client ⇒ 必然失败）一并拉进来 ⇒ 一堆假失败 +
    //   node_modules 解析错根。⇒ 这里把 include 显式钉在 src/ 下（root 对不对都不会越界），
    //   exclude 兜住依赖目录。★ 判据面要显式，不能靠「谁 cd 到哪儿」。
    include: ['src/**/*.{test,spec}.?(c|m)[jt]s?(x)'],
    exclude: ['**/node_modules/**', '**/dist/**'],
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
          // ⭐ 分包判定收口到 `src/utils/chunking.ts`（批次四百六十二）：规则搬到**普通
          // 模块**里 ⇒ 可被单测直接打（`chunking.test.ts` 用**真实 node_modules 依赖图**
          // 守住「markdown 生态闭包不跨 chunk」这条不变式）。
          //
          // 此前规则写在本文件里（构建期代码、测不到）⇒ 分包退化只能靠 vite 的
          // 「Circular chunk」告警发现，而**双向 chunk 环会让模块初始化序断裂 ⇒ 白屏**
          // （批次一百六十六实弹同族事故：x-markdown 落 markdown-vendor 引发的）。
          //
          // markdown 生态独立成块：经 ReportCard 的动态 import 按需加载（首屏不下载）。
          // ⚠️ 勿把 @ant-design/x-markdown 及其 deps 再往这里分流——x-markdown 随
          // antd-vendor 急加载，React.lazy 边界退化为无op，增量实测 ~24KB 可接受。
          return chunkForModule(id);
        },
      },
    },
  },
});
