#!/usr/bin/env node
// 前端 API 请求体类型化门禁（批次三百五十九）。
//
// # 拦什么
//
// `web/src/api/client.ts` 的 `post<T>(url, body: unknown)` —— body 是 `unknown`，
// **任何对象都能传**：字段名打错、类型写错都编译不出来。而请求体的**声明面在
// IDL**（`idl/<域>.thrift` 的 `*Req` → `make ts-gen` → `web/src/types/api/<域>.ts`），
// 故请求体应当用 `satisfies Partial<XxxReq>` 约束——判据面回到生产者：
// IDL 改字段 → 前端编译红，而不是上线后静默丢字段。
//
// 不加这道门禁，光靠「逐点加 satisfies」会**漏**：新增端点的人不会记得加，
// 于是新端点一出生就没有编译期保护——正是本门禁要防的。
//
// # 判据（AST，不用文本 grep）
//
// 文本 grep 判「这一行有没有 satisfies」会误判多行调用与变量形态的 body。
// 故走 TypeScript 编译器 API 逐个 AST 节点判定：
//   - body 是 `SatisfiesExpression` → 已约束；
//   - body 是标识符（`post(url, body)` 形态）→ **追变量声明**，看声明处是否
//     带 `satisfies`（含一层传递链：body 来自另一个已约束的变量）。
//
// # 豁免
//
//   - `*.test.ts`：测试桩的 body 是随手造的，不走 wire 契约；
//   - 无请求体的端点：IDL 里该方法**不带 req 参数**（如 POST /experts/reload），
//     没有字段可漂移。豁免表由 IDL 现场解析得出，不手写。
//
// # 退出码
//
// 0=通过；1=有未约束的调用点（逐条打印 文件:行号）。
import fs from 'node:fs';
import path from 'node:path';

// 动态 import typescript：静态 import 在依赖缺失时会抛 ERR_MODULE_NOT_FOUND
// 堆栈，门禁的报错面被冲掉（看不出是「没装依赖」还是「门禁本身坏了」）。
// 动态 import 才能把「依赖缺失」讲清楚。
let ts;
try {
  ts = (await import('typescript')).default;
} catch (err) {
  console.error('api-body-types: 无法加载 typescript——请先在 web/ 下执行 `pnpm install`（门禁依赖 TS 编译器 API 做 AST 判定）。');
  console.error(`  原始错误：${err?.message ?? err}`);
  process.exit(1);
}
const WEB_DIR = process.cwd();
const API_DIR = path.join(WEB_DIR, 'src', 'api');
const MAIN_IDL = path.join(WEB_DIR, '..', 'idl', 'bianque.thrift');

// URL 归一：把 :param 与 ${...} 统一成 {}，并剥掉 /api/v1 前缀。
function normUrl(p) {
  let s = p.replace('/api/v1', '');
  s = s.replace(/:[a-z_]+/g, '{}');
  s = s.replace(/\$\{[^}]*\}/g, '{}');
  return s;
}

// ── 1) 从 IDL 解析「无请求体的 post 端点」豁免表（判据在生产者，不手写）──
function noBodyPostPaths() {
  const out = new Set();
  if (!fs.existsSync(MAIN_IDL)) return out;
  const src = fs.readFileSync(MAIN_IDL, 'utf8');
  for (const line of src.split('\n')) {
    const m = line.match(/\(\s*api\.post="([^"]+)"\s*\)/);
    if (!m) continue;
    // 方法头带 `Xxx req` 参数 → 有请求体；不带 → 无请求体。
    if (!/\b\w+\.\w+Req\s+req\b/.test(line)) out.add(normUrl(m[1]));
  }
  return out;
}

const exemptPaths = noBodyPostPaths();

// ── 2) AST 遍历：找出未约束的 post 调用点 ──
//
// 用 TypeScript 的 **TypeChecker** 解析 body 标识符**指向哪个声明**——
// 同一文件里多个函数各有同名 `body` 变量（`const body = {...}`），按名字索引
// 会串味：实测按名字 map 时 3 个 `body` 里最后一个未约束 → 整表判 false，
// 门禁把已约束的调用点**误报**（假红）；改成 Set 又会反过来**漏报**（假绿，
// 比没有门禁更坏）。按符号解析是唯一既不假红也不假绿的做法。
const configPath = ts.findConfigFile(path.join(WEB_DIR, 'src'), ts.sys.fileExists, 'tsconfig.json');
const cfg = ts.readConfigFile(configPath, ts.sys.readFile);
const parsed = ts.parseJsonConfigFileContent(cfg.config, ts.sys, WEB_DIR);
const program = ts.createProgram(parsed.fileNames, parsed.options);
const checker = program.getTypeChecker();

const files = fs.readdirSync(API_DIR).filter((f) => f.endsWith('.ts'));
const violations = [];

for (const fname of files) {
  // 测试桩不走 wire 契约，豁免。
  if (fname.endsWith('.test.ts')) continue;

  const fpath = path.join(API_DIR, fname);
  const source = program.getSourceFile(fpath) ||
    ts.createSourceFile(fpath, fs.readFileSync(fpath, 'utf8'), ts.ScriptTarget.Latest, true);

  // 某标识符表达式是否受约束。三种形态都算「受约束」：
  //   1) `satisfies Partial<XxxReq>` —— 表达式级约束（对象字面量直传）；
  //   2) 变量声明带**类型标注**（`const body: XxxReq = {...}`）—— 声明级约束；
  //   3) 函数参数带类型标注（`req: XxxReq`）—— 形参级约束。
  //
  // 形态 2/3 的保护强度**不低于** `satisfies`（`Partial` 反而更松，
  // 对已标注的 body 加 satisfies 是画蛇添足还会削弱保护）——故不得要求
  // 「一律加 satisfies」，否则门禁会逼着人把强约束改成弱约束。
  function isConstrainedExpr(expr) {
    if (ts.isSatisfiesExpression(expr)) return true;
    if (ts.isIdentifier(expr)) {
      const sym = checker.getSymbolAtLocation(expr);
      const decl = sym && sym.valueDeclaration;
      if (!decl) return false;
      // 形态 3：函数参数（ParameterDeclaration）带类型标注
      if (ts.isParameter(decl) && decl.type) return true;
      // 形态 2：变量声明带类型标注
      if (ts.isVariableDeclaration(decl) && decl.type) return true;
      // 变量传递一层：const b2 = b1（b1 已约束）
      if (ts.isVariableDeclaration(decl) && decl.initializer) return isConstrainedExpr(decl.initializer);
    }
    return false;
  }

  // 本文件的 BASE 常量（脑域等模块用局部 BASE）。
  function findBaseConst() {
    for (const st of source.statements) {
      if (!ts.isVariableStatement(st)) continue;
      for (const decl of st.declarationList.declarations) {
        if (ts.isIdentifier(decl.name) && decl.name.text === 'BASE' && decl.initializer && ts.isStringLiteral(decl.initializer)) {
          return decl.initializer.text;
        }
      }
    }
    return null;
  }
  const baseConst = findBaseConst();

  function visit(node) {
    if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && node.expression.text === 'post') {
      const args = node.arguments;
      const urlArg = args[0];
      const bodyArg = args[1];
      if (bodyArg) {
        // 豁免：IDL 声明该端点无请求体
        let exempt = false;
        if (ts.isTemplateExpression(urlArg)) {
          const mm = urlArg.getText().match(/\$\{BASE\}([^`]*)`/);
          if (mm) exempt = exemptPaths.has(normUrl((baseConst || '/api/v1') + mm[1]));
        } else if (ts.isStringLiteral(urlArg)) {
          exempt = exemptPaths.has(normUrl(urlArg.text));
        }
        if (!exempt && !isConstrainedExpr(bodyArg)) {
          const lc = source.getLineAndCharacterOfPosition(node.getStart());
          violations.push(`${path.relative(WEB_DIR, fpath)}:${lc.line + 1}`);
        }
      }
    }
    ts.forEachChild(node, visit);
  }
  visit(source);
}

// ── 3) 报告 ──
if (violations.length > 0) {
  console.error('api-body-types: 以下 post 调用点的请求体未受 IDL 类型约束：');
  for (const v of violations) console.error(`  ${v}`);
  console.error('  修法：用 `satisfies Partial<XxxReq>` 约束请求体（Req 类型来自 ../types/api，IDL 生成件）。');
  process.exit(1);
}
console.log('api-body-types: 通过（src/api 下 post 调用点的请求体均受 IDL 类型约束）');
