// 控制台页面终端的 API/传输客户端（批次四百五十五）。
//
// ⭐ WebSocket 客户端放在 api/ 目录：**web 控制台的 HTTP/WS 一律经 src/api**
// （policy `web-fetch-client-only` 的判据面是裸 `fetch(`；`new WebSocket()` 不匹配
// 该正则，但把 WS 客户端也收进 api/ 才能让「传输面集中在 api/」这条纪律成立）。
//
// ⭐ 票据而非长期令牌：浏览器的 WS 握手带不了 Authorization 头。常见做法是把
// JWT 塞进 URL（octop 就是这么做的）——那会落进访问日志与代理日志。本仓用
// **一次性 60s 票据**：先经正常 Bearer 鉴权换票，握手只带票，用过即焚。
import { BASE, get } from './client';

export interface TerminalTicket {
  ticket: string;
  /** 过期时刻（unix 秒）。 */
  expires_at: number;
  ws_path: string;
  /** 服务端解析后的目标：'local'=本机，其余=目标主机地址。 */
  target: string;
  ttl_ms: number;
}

/**
 * 终端面能力探测（批次四百七十一）：**不换票、不建连**地问「我现在能不能用」。
 *
 * 用途：终端面缺省硬关（console.terminal.enabled），此前前端只有「换票」一条路
 * ⇒ 用户看到的是一个**可点的主按钮**，点完才知功能没开，状态还显示误导性的
 * 「连接失败」（服务端从未尝试连接）。⇒ 先探测再渲染：不可用时**禁用按钮 + 给可行动说明**。
 */
export interface TerminalCapability {
  /** 服务端是否开启了终端面。 */
  enabled: boolean;
  /** 当前身份是否有能力词（console.terminal；通常=admin）。 */
  authorized: boolean;
  /** 两者皆真才可用。 */
  usable: boolean;
  /** 不可用的原因（可用时为空串）。 */
  reason: string;
  /** WS 端点路径（服务端权威值）。 */
  ws_path: string;
}

/** 终端目标：local=本机（扁鹊服务端 shell），host=会话诊断目标主机。 */
export type TerminalTarget = 'local' | 'host';

/**
 * 换一张一次性终端票据（需 admin 角色；终端面缺省关闭时服务端 403）。
 *
 * @param target 'host' 时服务端从 session_id 解析目标主机——**客户端不能指定
 *               任意主机**（那是横向移动面），故这里只传目标种类。
 */
export function issueTerminalTicket(
  sessionID: string,
  target: TerminalTarget,
): Promise<TerminalTicket> {
  const q = new URLSearchParams({ target });
  if (target === 'host' && sessionID) q.set('session_id', sessionID);
  return get<TerminalTicket>(`${BASE}/console/terminal/ticket?${q.toString()}`);
}

/**
 * 探测终端面能力（不换票、不建连）。
 *
 * ⚠️ 探测失败（网络/服务不可达）**不阻断**使用：返回 null ⇒ 面板按「未知」处理，
 *   仍允许用户点连接（真连接失败会给出真实错误）。⇒ 探测是**增强**，不是闸门。
 */
export async function fetchTerminalCapability(): Promise<TerminalCapability | null> {
  try {
    return await get<TerminalCapability>(`${BASE}/console/terminal/capability`);
  } catch {
    return null;
  }
}

/**
 * 由票据拼出 WebSocket URL（同源；https 页面用 wss）。
 *
 * ⚠️ **路径取服务端返回的 `ws_path`**（批次四百七十一）：此前前端**硬编码**
 * `/console/terminal/ws`，把服务端明明已经返回的 `ws_path` 字段丢掉了
 * ⇒ 路径成了**两个事实源**（服务端常量 + 前端字面量），改任一边都会静默失配
 *   （表现：WS 握手 404/超时，前端永远停在「连接中…」）。
 * ⇒ 改为消费服务端返回值 ⇒ 路径单源在后端。
 */
export function terminalWsURL(ticket: string, wsPath?: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  // 兜底：服务端未给 ws_path 时用约定路径（后端常量口径）。
  const path = wsPath && wsPath.startsWith('/') ? wsPath : '/console/terminal/ws';
  return `${proto}//${window.location.host}${path}?ticket=${encodeURIComponent(ticket)}`;
}
