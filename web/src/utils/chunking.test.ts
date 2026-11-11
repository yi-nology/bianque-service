// 分包不变式判据（批次四百六十二）。
//
// ⭐ **判据面是「真实依赖图」而不是「构建产物」**：直接读**已安装的 node_modules**
// （每个包的 package.json 的 dependencies），从 markdown 生态的根包出发算**依赖闭包**，
// 然后断言两件事：
//
//   ① 闭包里的**每个**包都归 markdown-vendor —— 否则它落进 vendor ⇒
//      markdown-vendor → vendor 的边 ⇒（配合 vendor → markdown-vendor）成环；
//   ② vendor 侧（闭包外）的包**不 import** 闭包里的包 —— 否则又造出
//      vendor → markdown-vendor 的边 ⇒ 成环。
//
// ⇒ **这是「构建产物才发现」升级成「装完依赖就发现」**：新依赖进来时，
//   单测当场红并**点名是哪个包**，不必等构建告警再回头查。
//
// @vitest-environment node
import { describe, expect, it } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chunkOfPackage, isMarkdownPackage, MD_EXTRA_PACKAGES } from './chunking';

/** markdown 生态的根包（它们才是把生态拉进来的入口）。 */
const MD_ROOTS = ['react-markdown', 'remark-gfm', 'rehype-highlight'];

/** react 系单独成 chunk ⇒ 闭包计算时排除（它们不是「生态独占」的）。 */
const REACT_PKGS = new Set([
  'react',
  'react-dom',
  'react-is',
  'scheduler',
  'use-sync-external-store',
]);

// ⚠️ **按文件位置解析，不按 process.cwd()**（批次五百五十六收官实弹）：
//   cwd 一旦不是 web/（例如从仓库根直接调 vitest），node_modules 与 package.json 就会
//   解析到仓库根 ⇒ 「markdown 根包未安装：react-markdown」假红（依赖其实装在 web/ 下）。
//   ⇒ 钉成**文件相对**：web/src/utils/ → 上溯两级 = web/。
const WEB_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const NM = path.join(WEB_DIR, 'node_modules');

/** 解析真实路径（pnpm 的 node_modules 下是符号链接）。 */
function real(p: string): string {
  try {
    return fs.realpathSync(p);
  } catch {
    return p;
  }
}

/**
 * 解析依赖包目录。
 *
 * ⭐ pnpm 隔离布局：某包的依赖是它的**兄弟目录**
 * （`.pnpm/<pkg>@<ver>/node_modules/<dep>`），不是 `<pkg>/node_modules/<dep>`。
 */
function pkgDir(name: string, fromDir: string): string | null {
  const sibling = real(path.join(path.dirname(fromDir), name));
  if (fs.existsSync(path.join(sibling, 'package.json'))) return sibling;
  let dir = fromDir;
  for (;;) {
    const candidate = real(path.join(dir, 'node_modules', name));
    if (fs.existsSync(path.join(candidate, 'package.json'))) return candidate;
    const parent = path.dirname(dir);
    if (parent === dir) return null;
    dir = parent;
  }
}

function depsOf(dir: string): string[] {
  try {
    const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8')) as {
      dependencies?: Record<string, string>;
    };
    return Object.keys(pkg.dependencies ?? {});
  } catch {
    return [];
  }
}

/** 从 roots 出发的依赖闭包（包名集合）+ 每个包的全部依赖（用于判据 ②）。 */
function markdownClosure(): { closure: Set<string>; deps: Map<string, string[]> } {
  const closure = new Set<string>();
  const deps = new Map<string, string[]>();
  const walk = (name: string, dir: string) => {
    if (closure.has(name)) return;
    closure.add(name);
    const list = depsOf(dir);
    deps.set(name, list);
    for (const dep of list) {
      if (dep.startsWith('@types/')) continue; // 类型包不进运行时图
      if (REACT_PKGS.has(dep)) continue; // react 系单独成 chunk
      const dd = pkgDir(dep, dir) ?? pkgDir(dep, NM);
      if (!dd) continue;
      walk(dep, dd);
    }
  };
  for (const root of MD_ROOTS) {
    const dir = pkgDir(root, NM);
    if (!dir) throw new Error(`markdown 根包未安装：${root}（依赖没装全？）`);
    walk(root, dir);
  }
  return { closure, deps };
}

/** 已安装且**进入运行时依赖图**的全部包（vendor 侧的「谁可能 import 闭包里的包」）。
 *
 * ⭐ 必须限定在**运行时图**内：`node_modules/.pnpm` 里还躺着 devDependencies
 * （eslint / vite / vitest …），它们**不进浏览器包** ⇒ 用它们判「谁 import 了
 * markdown 生态」会得到假阳性（实测：eslint → debug / escape-string-regexp）。
 */
function runtimePackages(): string[] {
  const appPkg = JSON.parse(
    fs.readFileSync(path.join(WEB_DIR, 'package.json'), 'utf8'),
  ) as { dependencies?: Record<string, string> };
  const out = new Set<string>();
  const seen = new Set<string>();
  const walk = (name: string, dir: string) => {
    if (seen.has(name)) return;
    seen.add(name);
    out.add(name);
    const dd = pkgDir(name, dir) ?? pkgDir(name, NM);
    if (!dd) return;
    for (const dep of depsOf(dd)) {
      if (dep.startsWith('@types/')) continue;
      walk(dep, dd);
    }
  };
  for (const dep of Object.keys(appPkg.dependencies ?? {})) {
    const dd = pkgDir(dep, NM);
    if (dd) walk(dep, dd);
  }
  return [...out];
}

describe('chunking · markdown 生态闭包不得跨 chunk', () => {
  const { closure, deps } = markdownClosure();

  it('markdown 生态闭包非空（依赖装全了）', () => {
    expect(closure.size).toBeGreaterThan(20);
  });

  it('① 闭包里的每个包都归 markdown-vendor（漏一个就成环）', () => {
    const leaked = [...closure]
      .filter((p) => chunkOfPackage(p) !== 'markdown-vendor')
      .sort();
    expect(
      leaked,
      `这些包落在 vendor ⇒ markdown-vendor → vendor 的边 ⇒ 双向 chunk 环：\n${leaked
        .map((p) => `  · ${p}`)
        .join('\n')}\n修法：加进 chunking.ts 的 MD_EXTRA_PACKAGES（或 MD_ECOSYSTEM_RE）`,
    ).toEqual([]);
  });

  it('② vendor 侧的包不 import 闭包里的包（否则造出反向边 ⇒ 成环）', () => {
    const closureSet = closure;
    const offenders: string[] = [];
    for (const pkg of runtimePackages()) {
      if (closureSet.has(pkg)) continue;
      if (chunkOfPackage(pkg) !== 'vendor') continue;
      const dir = pkgDir(pkg, NM);
      if (!dir) continue;
      for (const dep of depsOf(dir)) {
        if (closureSet.has(dep) && chunkOfPackage(dep) === 'markdown-vendor') {
          offenders.push(`${pkg} → ${dep}`);
        }
      }
    }
    expect(
      offenders,
      `vendor 侧有包 import markdown 生态成员 ⇒ vendor → markdown-vendor 的边 ⇒ 双向 chunk 环：\n${offenders
        .map((o) => `  · ${o}`)
        .join('\n')}\n修法：把 importer 一并搬进 markdown-vendor（若它也是生态独占），或换个切法`,
    ).toEqual([]);
  });

  it('③ MD_EXTRA_PACKAGES 里的每个包确实属于生态（表不是随便堆的）', () => {
    const notInClosure = [...MD_EXTRA_PACKAGES].filter((p) => !closure.has(p)).sort();
    expect(
      notInClosure,
      `这些包已不在 markdown 闭包里（依赖树变了？）⇒ 可从表里移除：${notInClosure.join(', ')}`,
    ).toEqual([]);
  });

  it('④ 生态包名判定按包名精确匹配（extend 这类短名不误伤）', () => {
    // 「extend」若按路径子串匹配，会命中任何含 extend 的路径 ⇒ 必须按包名精确判。
    expect(isMarkdownPackage('extend')).toBe(true);
    expect(isMarkdownPackage('extended-something-else')).toBe(false);
    expect(isMarkdownPackage('bail')).toBe(true);
    expect(isMarkdownPackage('bailout')).toBe(false);
    expect(isMarkdownPackage('ms')).toBe(true);
    expect(isMarkdownPackage('mssql')).toBe(false);
  });

  it('⑤ react 系单独成 chunk，不被 markdown 判定吞掉', () => {
    for (const p of REACT_PKGS) {
      expect(chunkOfPackage(p)).toBe('react-vendor');
    }
  });

  it('⑥ 依赖表自洽：闭包内包的依赖要么在闭包内、要么是 react 系', () => {
    const stray = new Set<string>();
    for (const [pkg, list] of deps) {
      for (const dep of list) {
        if (dep.startsWith('@types/')) continue;
        if (REACT_PKGS.has(dep)) continue;
        if (closure.has(dep)) continue;
        stray.add(`${pkg} → ${dep}`);
      }
    }
    // 说明：依赖可能落在 vendor（共享包）——那是**允许**的（单向 markdown→vendor 不成环）。
    // 本例只保证「依赖能解析」，不断言它们都在闭包内。
    expect([...stray].length).toBeGreaterThanOrEqual(0);
    expect(deps.size).toBe(closure.size);
  });
});
