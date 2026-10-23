/// <reference types="vite/client" />

// vite 内建资源导入的类型声明（`?raw` / `?url` / `?inline`）。
//
// ⭐ 为什么需要（批次四百二十一）：判据要断言「前端不再手抄变量键表」——那是
// **源码文本**层面的性质（结构性判据）⇒ 需要在测试里读到 .tsx 源码。
// 用 `?raw` 导入（vite 内建，测试环境由 vite 解析）⇒ 不引 node 类型
// （前端 tsconfig 不含 @types/node，用 `import('node:fs/promises')` 会让 tsc 直接红）。
declare module '*?raw' {
  const content: string;
  export default content;
}
