// 外部接入面（extapi）探活 API（批次四百五十四）。
//
// # 为什么只有一个「探活」而不是一整套 CRUD
//
// 外部接入面是**独立服务**（internal/extapi，独立端口、自己的 Bearer token、自己的
// CORS 白名单），与主服务面（/api/v1）**不是同一个进程也不是同一套鉴权** ⇒ 主服务面
// 拿不到它的配置，extapi 也不认主服务的 JWT。
//
// ⇒ 控制台这一页刻意只做两件事：
//   ① **探活**（这个面开没开、公开基址在哪）——用**公开静态件**探测，不用数据面；
//   ② **接入向导**（怎么开、怎么登记来源、片段怎么贴）——静态内容，不必依赖后端。
//
// 为什么探活**用静态件而不是 /v1/meta**：/v1/meta 是数据面（要 token），拿它探活会
// 在控制台里触发全局 401 登录框（client.ts 的 throwIfUnauthorized）⇒ 一次无害的
// 探测把用户弹到登录框，是最坏的探活设计。widget.js 是**公开静态件**（宿主页面必须
// 先取到脚本才谈填 token），用它探活既能区分「服务在跑」又不惊动鉴权面。
//
// ⚠️ 探活**故意用 HEAD**：Go 的 ServeMux 里 "GET /x" 同时匹配 GET 与 HEAD ⇒ HEAD
// 返回同样的状态码但**不传 22KB 脚本体**。
//
// # 为什么不加一个主服务面的 extapi 概览端点
//
// 那要改 IDL + 生成 wire 类型 + 后端聚合，而它带回的东西（token 明文、allowed_origins
// 全文）**前端本来就不该看到**（token 是 bearer 凭据，回显即进浏览器历史/日志）。
// ⇒ 现状：控制台只给「说明 + 探活」，token 由管理员从服务端配置面自己管。
import { token } from './client';

/** 外部接入面在公开域名下的路径前缀（nginx 反代到 extapi 独立端口）。 */
export const EXTAPI_PREFIX = '/extapi/';

/**
 * 外部接入面的公开基址（**不带尾斜杠**）。
 *
 * ⚠️ 尾斜杠会让拼出来的路径变成 `/extapi//v1/...` ⇒ 服务端 Go mux 触发路径清理
 * **301** ⇒ 浏览器把 POST 降级成 GET ⇒ 建运行失败。挂件自身会在 readConfig 里
 * 去掉尾斜杠，但**页面上给接入方复制的片段不能带** ⇒ 这里统一不带。
 */
export function extapiBase(): string {
  return `${window.location.origin}/extapi`;
}

/** 接入演示页（公开：挂件外观 + 嵌入片段 + 工作流清单预览）。页面路径**要**尾斜杠。 */
export function extapiDemoUrl(): string {
  return `${window.location.origin}${EXTAPI_PREFIX}`;
}

/** 探活结果：区分「没开」与「开了」。 */
export type ExtApiProbe =
  | { state: 'online'; ms: number }
  | { state: 'offline'; reason: string }
  | { state: 'forbidden'; reason: string };

/**
 * 探活外部接入面（HEAD 公开静态件；**不触发全局 401 登录框**）。
 *
 * ⚠️ 这里刻意**不走 client.get()**：client 的信封解包与 401 全局回调对「探一个
 * 可能没开的独立服务」都不合适（401 会弹登录框）。故在 api 层内直接 fetch，
 * 只读状态码，不解包。
 */
export async function probeExtApi(): Promise<ExtApiProbe> {
  const t0 = Date.now();
  try {
    const r = await fetch(`${EXTAPI_PREFIX}widget.js`, {
      method: 'HEAD',
      headers: token() ? { Authorization: `Bearer ${token()}` } : {},
    });
    if (r.status === 200) return { state: 'online', ms: Date.now() - t0 };
    if (r.status === 401 || r.status === 403) {
      return { state: 'forbidden', reason: `静态件返回 ${r.status}（鉴权面异常）` };
    }
    return { state: 'offline', reason: `静态件返回 HTTP ${r.status}` };
  } catch (e) {
    return { state: 'offline', reason: e instanceof Error ? e.message : '网络不可达' };
  }
}

/**
 * 生成可复制的嵌入片段（接入方直接贴进页面 `</body>` 前）。
 *
 * ⭐ 抽成函数是为了**可测**：这个字符串是**接入方拿到的东西**，拼错一个斜杠
 * 就是「复制过去挂不上」——而它在开发机上永远看不出来（开发机是同源相对路径）。
 * ⇒ 判据钉在真正被拼出来的字符串上（见 api/extapi.test.ts）。
 */
export function extapiEmbedSnippet(opts?: { token?: string; workflow?: string }): string {
  const base = extapiBase();
  const attrs = [`src="${base}/widget.js"`, `data-api="${base}"`];
  const t = (opts?.token ?? '').trim();
  attrs.push(`data-token="${t || 'YOUR_TOKEN'}"`);
  const wf = (opts?.workflow ?? '').trim();
  if (wf) attrs.push(`data-workflow="${wf}"`);
  return `<script ${attrs.join(' ')}></script>`;
}
