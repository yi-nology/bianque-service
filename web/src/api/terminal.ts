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
  ttl_ms: number;
}

/** 换一张一次性终端票据（需 admin 角色；终端面缺省关闭时服务端 403）。 */
export function issueTerminalTicket(): Promise<TerminalTicket> {
  return get<TerminalTicket>(`${BASE}/console/terminal/ticket`);
}

/** 由票据拼出 WebSocket URL（同源；https 页面用 wss）。 */
export function terminalWsURL(ticket: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}/console/terminal/ws?ticket=${encodeURIComponent(ticket)}`;
}
