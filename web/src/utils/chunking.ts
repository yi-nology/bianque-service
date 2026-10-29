// 前端分包规则（批次四百六十一；批次四百六十二修正 markdown↔vendor 双向 chunk 环）。
//
// ⭐ **为什么单独成文件**：`vite.config.ts` 里的 manualChunks 是**构建期**代码，
// vitest 测不到 ⇒ 分包规则曾经可以在**没人察觉**的情况下退化。抽成普通模块后，
// 「分包会不会成环」就有判据可打了（见 `chunking.test.ts`：用**真实 node_modules
// 依赖图**算出闭包并断言无环）。
//
// ⭐ **环的来龙去脉**（批次四百六十二实弹）：
//   markdown-vendor → vendor ：markdown 生态有一批**依赖名不自带生态特征**的包
//     （bail / ccount / devlop / extend / is-plain-obj / lowlight / highlight.js …），
//     它们不在原正则里 ⇒ 落进 vendor；
//   vendor → markdown-vendor ：`rehype-highlight`（在 vendor）import 了
//     `hast-util-to-text` / `unist-util-visit` / `vfile`（在 markdown-vendor）。
//   ⇒ 双向成环。批次一百六十六记过同族事故：**双向 chunk 环 ⇒ 模块初始化序断裂 ⇒
//   白屏**（当时是 x-markdown 落 markdown-vendor 引发的）。本批是同一族的新成员。
//
// ⭐ **修法**：把 markdown 生态的**闭包**整体放进 markdown-vendor —— 不是「补几个包名」
//   的补丁式修法，而是**按依赖闭包切**（`chunking.test.ts` 用真实依赖图守住这条不变式）。
//
// ⚠️ 本模块**不 import 任何 node 内建**（只用纯字符串/正则判定）⇒ 它既能被
// `vite.config.ts`（构建期、Node）用，也能被单测用，且**不会被误打进浏览器包**。
// 读 node_modules 的活儿在**测试文件**里做（那边才需要 node 内建与 @types/node）。

/**
 * markdown/unified 生态的**家族前缀**（按包名匹配，非按路径子串）。
 *
 * ⚠️ 按**包名**而不是按 id 子串：`extend` / `bail` / `debug` 这类短名按子串匹配会
 * 误伤别的包（`extend` 会命中任何含 "extend" 的路径）⇒ 统一抽包名再判。
 */
const MD_ECOSYSTEM_RE =
  /^(react-markdown|remark-.*|rehype-.*|unified|micromark.*|mdast.*|hast.*|unist.*|vfile.*|bail|trough|zwitch|character-entit.*|property-information|space-separated-tokens|comma-separated-tokens|html-url-attributes)$/;

/**
 * markdown 生态闭包里**名字不带生态特征**的成员（实测清单，非拍脑袋）。
 *
 * 它们都只被生态内部的包 import ⇒ 与 markdown 生态同进同出。
 * ⚠️ 这张表要靠 `chunking.test.ts` 守：真实依赖图里若多出新的「生态内依赖」而不在表里，
 * 那条用例会红并**点名是哪个包** ⇒ 加进本表即可（不必重跑构建才发现）。
 */
export const MD_EXTRA_PACKAGES: ReadonlySet<string> = new Set([
  '@ungap/structured-clone',
  'ccount',
  'character-reference-invalid',
  'debug',
  'decode-named-character-reference',
  'dequal',
  'devlop',
  'escape-string-regexp',
  'estree-util-is-identifier-name',
  'extend',
  'highlight.js',
  'inline-style-parser',
  'is-alphabetical',
  'is-alphanumerical',
  'is-decimal',
  'is-hexadecimal',
  'is-plain-obj',
  'longest-streak',
  'lowlight',
  'markdown-table',
  'ms',
  'parse-entities',
  'stringify-entities',
  'style-to-js',
  'style-to-object',
  'trim-lines',
]);

/**
 * 从模块 id 抽出**包名**。
 *
 * 处理 pnpm 隔离布局：`…/node_modules/.pnpm/<pkg>@<ver>/node_modules/<pkg>/file.js`
 * ⇒ 取**最后一个** `node_modules/` 之后的段（scoped 包取两段）。
 *
 * @param id vite 的模块 id（或绝对路径）
 */
export function packageNameOf(id: string): string {
  const normalized = id.split('?')[0].split('#')[0];
  const idx = normalized.lastIndexOf('node_modules/');
  if (idx < 0) return '';
  const rest = normalized.slice(idx + 'node_modules/'.length);
  const parts = rest.split('/');
  if (!parts[0]) return '';
  if (parts[0].startsWith('@')) return parts.length > 1 ? `${parts[0]}/${parts[1]}` : parts[0];
  return parts[0];
}

/** 该包是否属于 markdown 生态（⇒ 归 markdown-vendor）。 */
export function isMarkdownPackage(pkg: string): boolean {
  if (!pkg) return false;
  return MD_ECOSYSTEM_RE.test(pkg) || MD_EXTRA_PACKAGES.has(pkg);
}

/** 包名 → chunk 名（仅 node_modules 侧的三档；app 自身代码返回空串＝不归 chunk）。 */
export type ChunkName = 'antd-vendor' | 'markdown-vendor' | 'react-vendor' | 'vendor';

export function chunkOfPackage(pkg: string): ChunkName | '' {
  if (!pkg) return '';
  if (pkg === 'antd' || pkg.startsWith('@ant-design/')) return 'antd-vendor';
  if (pkg.startsWith('@rc-component/') || pkg.startsWith('rc-')) return 'antd-vendor';
  if (isMarkdownPackage(pkg)) return 'markdown-vendor';
  if (
    pkg === 'react' ||
    pkg === 'react-dom' ||
    pkg === 'react-is' ||
    pkg === 'scheduler' ||
    pkg === 'use-sync-external-store'
  ) {
    return 'react-vendor';
  }
  return 'vendor';
}

/** 供 vite.config.ts 直接使用的 chunk 归属判定。 */
export function chunkForModule(id: string): ChunkName | undefined {
  const pkg = packageNameOf(id);
  return chunkOfPackage(pkg) || undefined;
}
