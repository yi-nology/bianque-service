// fetch 统一封装：信封解包、ApiError、401 全局回调、超时、强制 JSON POST。
import type { Envelope } from '../types/api';
import { lsGetString, lsRemove, lsSetString } from '../utils/localStorage';

const BASE = '/api/v1';
const TIMEOUT_MS = 10_000;

export { BASE };

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

// errMsg 组件面错误兜底单源（批次三十一收敛 27 处样板）：Error 取 message，
// 其余（非 Error throw/未知）回退 fallback。
export function errMsg(e: unknown, fallback: string): string {
  return e instanceof Error ? e.message : fallback;
}

// ── 用户可读错误（批次四百七十）──
//
// 缺陷本体：服务端 5xx 经 middleware 折叠成**英文黑话**（"internal server error"），
// 前端 `errMsg` 直接透传 ⇒ 用户在工作台面板里看到一串英文，完全不知道发生了什么、
// 更不知道该做什么（实弹：目标主机文件面不可用 ⇒ 面板里裸显 "internal server error"）。
//
// ⇒ 把「服务端通用错误码」翻译成**可行动的中文提示**；服务端已给出可读中文时
//   （如「目标主机文件面不可用」）原样透传，不覆盖。
//
// ⚠️ 边界：**只翻译通用码**（500/502/503/504 等无信息量的），不翻译业务错误
//   （400/403/409 等服务端已说清原因），避免把具体原因抹成笼统话术。
const STATUS_HINTS: Record<number, string> = {
  500: '服务端内部错误，请稍后重试',
  502: '网关错误：上游服务未正常响应',
  503: '服务暂不可用（依赖组件未就绪）',
  504: '请求超时：上游服务响应过慢',
};

/**
 * 把异常转成**面向用户的中文提示**。
 *
 * @param e 捕获到的异常
 * @param fallback 兜底文案（当异常不带任何信息时用）
 */
export function errMsgUser(e: unknown, fallback: string): string {
  if (e instanceof ApiError) {
    const raw = (e.message ?? '').trim();
    // 服务端已给出可读中文（非英文黑话）⇒ 原样透传。
    if (raw && !/^[a-z\s]+$/i.test(raw)) return raw;
    const hint = STATUS_HINTS[e.status];
    return hint ? `${hint}（${raw || fallback}）` : raw || fallback;
  }
  return errMsg(e, fallback);
}

// 401 全局解耦：任意层请求未鉴权时弹鉴权框，调用方无需逐点 instanceof 判断。
let unauthorizedHandler: (() => void) | null = null;
export function setUnauthorizedHandler(cb: () => void): void {
  unauthorizedHandler = cb;
}

// 绕过 request() 封装的调用方（SSE fetch 流）上报 401 用：触发同一全局鉴权框。
export function notifyUnauthorized(): void {
  unauthorizedHandler?.();
}

// TOKEN_CHANGED_EVENT token 变更广播事件名：setToken 实际变更时派发——长连接消费方
// （useSessionEvents）监听它在重新登录后自动重连（此前 401 停连后 effect 不观察
// token，JWT 过期→重新登录事件流死到手动刷新，多轮时间线退化裸骨架）。
export const TOKEN_CHANGED_EVENT = 'bq-token-changed';

export function token(): string {
  return lsGetString('bianque_token') ?? '';
}

export function setToken(v: string): void {
  const t = v.trim();
  const prev = token();
  if (t) lsSetString('bianque_token', t);
  else lsRemove('bianque_token');
  if (t !== prev && typeof window !== 'undefined') {
    window.dispatchEvent(new Event(TOKEN_CHANGED_EVENT));
  }
}

// clientId 匿名身份锚点（spec 2026-09-21-identity-isolation-accesslog）：首次访问
// 生成 UUID 持久化，之后每请求经 X-Client-ID 头上送——匿名会话归属与每日配额都锚在它。
// crypto.randomUUID 缺省兜底（麒麟等老内核）：时间戳+随机段拼接。
export function clientId(): string {
  let id = lsGetString('bianque_client_id') ?? '';
  if (!id) {
    id =
      typeof crypto !== 'undefined' && 'randomUUID' in crypto
        ? crypto.randomUUID()
        : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
    lsSetString('bianque_client_id', id);
  }
  return id;
}


function authHeaders(): Record<string, string> {
  const h: Record<string, string> = {};
  const t = token();
  if (t) h['Authorization'] = `Bearer ${t}`;
  h['X-Client-ID'] = clientId(); // 匿名身份锚点（后端隔离/配额键；登录态仅作冗余标识）
  return h;
}

// AbortSignal.timeout 是 Chromium 103+ 才有的 API，麒麟等国产系统自带内核普遍更老，
// 直接调用抛 TypeError 全站请求挂死——手写 AbortController+setTimeout 等价实现。
// 请求先于超时完成时，孤儿定时器到点 abort 一个无人监听的 signal，为无害 no-op。
function timeoutSignal(ms: number): AbortSignal {
  if (typeof AbortSignal.timeout === 'function') return AbortSignal.timeout(ms);
  const ctl = new AbortController();
  setTimeout(() => ctl.abort(), ms);
  return ctl.signal;
}

// 401 全局处理唯一路径：触发回调并抛统一 ApiError（request/getText 共用）。
// 文案面向使用者（登录框是唯一处置面）；轮询类 UI 对 401 静默（isAuthError），
// 否则未登录态每 30s 轰一条 toast（2026-09-22 215 开鉴权首日实弹）。
// hadToken=请求发出时是否已带 token：未带而现在带 ⇒ 登录竞态（登录前在途请求的迟到
// 401）——此时用户刚登录成功，弹框只会把刚关上的登录框又拉起来且闩已清永挂
//（2026-09-25 215 实弹：登录成功后登录框不消失）；真实过期与纯匿名照常弹。
function throwIfUnauthorized(r: Response, url: string, hadToken: boolean): void {
  // 认证端点自身的 401 携带业务语义（用户名或密码错误/旧密码错误/邀请码无效）：
  // 原样走信封解析交给表单内联呈现，不被通用文案劫持、不触发全局登录框
  //（2026-09-22 实弹：登录框里输错密码，看到的是「请先配置 JWT」的 dev 话术）。
  if (url.includes('/api/v1/auth/')) return;
  if (r.status === 401) {
    const loginRace = !hadToken && token() !== ''; // 发出时匿名、响应时已登录 ⇒ 登录竞态
    if (!loginRace) unauthorizedHandler?.();
    throw new ApiError(401, '未登录或登录已过期，请重新登录');
  }
}

// 该错误是否为「未登录/登录过期」：轮询与列表装载面据此静默（登录框已接管提示）。
export function isAuthError(e: unknown): boolean {
  return e instanceof ApiError && e.status === 401;
}

async function request<T>(url: string, init?: RequestInit, timeoutMs: number = TIMEOUT_MS): Promise<T> {
  const hadToken = token() !== ''; // 发出时是否已带凭据（401 登录竞态判别，见 throwIfUnauthorized）
  const r = await fetch(url, {
    ...init,
    headers: { ...authHeaders(), ...(init?.headers as Record<string, string> | undefined) },
    signal: timeoutSignal(timeoutMs),
  });
  throwIfUnauthorized(r, url, hadToken);
  const body = (await r.json().catch(() => ({ code: r.status, message: r.statusText }))) as Partial<Envelope<T>>;
  if (body.code !== 0) throw new ApiError(body.code ?? r.status, body.message ?? '请求失败');
  return body.data as T;
}

export function get<T>(url: string): Promise<T> {
  return request<T>(url);
}

// POST 必须带 JSON Content-Type（hz 绑定层依赖）。timeoutMs 供长耗时端点放宽
//（NL 生成走真 LLM 实测 10~54s，10s 缺省必断——215 实弹 openresty 499 三连在案：
// 客户端到点弃单，服务端 200 被整份丢弃，用户看到「生成失败」）。
//
// # 请求体类型参数（批次三百五十九）
//
// body 此前是 `unknown`——**任何对象都能传**，字段名打错、类型写错都编译不出来。
// 而请求体的**声明面在 IDL**（`idl/<域>.thrift` 的 `*Req` 结构 → `make ts-gen`
// 生成 `web/src/types/api/<域>.ts` 的同名接口），故请求体类型不必手写：
// 调用点用 `satisfies Partial<XxxReq>` 约束即可，**判据面回到生产者**。
//
// 为什么是 `Partial` 而不是直接用 Req 类型：IDL 的 Req 字段 93% 标的是
// **非 optional**（Go 侧零值 = 省略该键），而前端实际就是「只传用得到的键、
// 其余传 undefined」——直接用 Req 类型会要求所有键都在，与真实语义不符。
// `Partial` 表达的是「键集与类型须落在 IDL 声明内」，正是漂移检测要的判据。
//
// 为什么不用第二个泛型参数（`post<TResp, TReq>`）：TS **不允许省略中间类型实参**
// ——显式给了 TReq 就得显式给 TResp，等于把响应类型从「靠返回类型注解反推」
// 逼成「每个调用点手写一遍」（实测 102 个调用点），得不偿失。故类型约束放在
// 调用点的 `satisfies` 上，`post` 签名与响应泛型反推能力**完全不变**。
export function post<T>(url: string, body: unknown, timeoutMs: number = TIMEOUT_MS): Promise<T> {
  return request<T>(
    url,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    },
    timeoutMs,
  );
}

// DELETE（无请求体；与 get/post 同一信封与超时口径）。
export function del<T>(url: string): Promise<T> {
  return request<T>(url, { method: 'DELETE' });
}

// GET /cases/:id/report 为 Markdown 直出，不走信封。
export async function getText(url: string): Promise<string> {
  const hadToken = token() !== '';
  const r = await fetch(url, { headers: authHeaders(), signal: timeoutSignal(TIMEOUT_MS) });
  throwIfUnauthorized(r, url, hadToken); // 与 request() 同一 401 路径：报告端点未鉴权时也要弹鉴权框
  if (!r.ok) throw new ApiError(r.status, `请求失败（HTTP ${r.status}）`);
  return r.text();
}

// multipart 上传（批次八十三附件面）：Content-Type 由浏览器生成 boundary，勿手工设；
// 大文件宽限 60s（单文件上限由后端 conf 钳制）。信封与 401 路径同 request()。
export async function postForm<T>(url: string, form: FormData, timeoutMs = 60_000): Promise<T> {
  const hadToken = token() !== '';
  const r = await fetch(url, {
    method: 'POST',
    headers: authHeaders(),
    body: form,
    signal: timeoutSignal(timeoutMs),
  });
  throwIfUnauthorized(r, url, hadToken);
  const body = (await r.json().catch(() => ({ code: r.status, message: r.statusText }))) as Partial<Envelope<T>>;
  if (body.code !== 0) throw new ApiError(body.code ?? r.status, body.message ?? '上传失败');
  return body.data as T;
}

// 鉴权二进制下载（体直写端点，无信封）：大文件宽限 60s。
export async function getBlob(url: string, timeoutMs = 60_000): Promise<Blob> {
  const hadToken = token() !== '';
  const r = await fetch(url, { headers: authHeaders(), signal: timeoutSignal(timeoutMs) });
  throwIfUnauthorized(r, url, hadToken);
  if (!r.ok) throw new ApiError(r.status, `下载失败（HTTP ${r.status}）`);
  return r.blob();
}
