// 身份 store（spec 2026-09-21-identity-isolation-accesslog）：当前 viewer 状态 +
// 登录/注册/退出的唯一入口。token 落 localStorage（与手动 JWT 同通道），刷新后
// bootstrap() 经 /auth/me 恢复身份态。
import { create } from 'zustand';
import * as authApi from '../api/auth';
import { clientId, setToken } from '../api/client';
import { lsRemove, lsSetString } from '../utils/localStorage';

export type Role = 'admin' | 'user' | 'anonymous';

interface AuthState {
  identity: string;
  role: Role;
  remaining: number; // 匿名今日剩余提问；-1=不限
  defaultPassword: boolean; // 播种缺省口令未改
  loginOpen: boolean;
  anonEscaped: boolean; // 用户已关闭自动弹起的登录框（401 不再骚扰；登录成功自动清闩）
  bootstrap: () => Promise<void>;
  refresh: () => Promise<void>;
  login: (username: string, password: string) => Promise<void>;
  register: (username: string, password: string, inviteCode: string) => Promise<void>;
  logout: () => void;
  setLoginOpen: (open: boolean) => void;
  setAnonEscaped: (v: boolean) => void;
  setDefaultPassword: (v: boolean) => void;
}

function applyResult(r: authApi.LoginResultView) {
  setToken(r.token);
  lsSetString('bianque_role', r.role);
  lsSetString('bianque_username', r.username);
}

// IDL 生成件 role 字段是 string；store 用三态 union——运行时收窄单源（非 token 档回落匿名）。
// viewer（批次二百六十七只读档）UI 层收敛为 user：读面菜单与 user 同权（服务端写闸
// 403 是能力单源，前端不重复建模第四态——批271 收敛，此前 viewer 折 anonymous 控制台全空）。
function roleOf(s: string): Role {
  return s === 'admin' ? 'admin' : s === 'user' || s === 'viewer' ? 'user' : 'anonymous';
}

export const useAuthStore = create<AuthState>((set, get) => ({
  identity: 'anon',
  role: 'anonymous',
  remaining: -1,
  defaultPassword: false,
  loginOpen: false,
  anonEscaped: false,

  // bootstrap App 挂载时调用：有 token→me 恢复身份；无 token→匿名态（含额度可视）。
  // 与 refresh 同一实现（曾逐字复制两份）。
  bootstrap: async () => {
    // OIDC 回调落流（批次九十二）：302 带 ?token=/?sso_error= 落 console——token 入库
    // 即焚 URL（replaceState）；错误弹登录框（本地口令可兜底重试）。
    const q = new URLSearchParams(window.location.search);
    const ssoToken = q.get('token');
    const ssoErr = q.get('sso_error');
    if (ssoToken || ssoErr) {
      if (ssoToken) setToken(ssoToken);
      q.delete('token');
      q.delete('sso_error');
      const qs = q.toString();
      window.history.replaceState({}, '', window.location.pathname + (qs ? `?${qs}` : '') + window.location.hash);
      if (ssoErr) console.warn('[sso]', ssoErr);
      if (ssoErr && !ssoToken) set({ loginOpen: true });
    }
    await get().refresh();
  },

  // refresh 问答后刷新剩余额度（匿名额度可视）；服务端不可达静默保持现态。
  refresh: async () => {
    try {
      const info = await authApi.me();
      set({ identity: info.identity, role: roleOf(info.role), remaining: info.remaining });
    } catch {
      // 静默：额度展示失败不影响主链路
    }
  },

  login: async (username, password) => {
    const r = await authApi.login(username, password, clientId());
    applyResult(r);
    set({ identity: r.username, role: roleOf(r.role), defaultPassword: r.default_password, loginOpen: false, anonEscaped: false });
    await get().refresh();
  },

  register: async (username, password, inviteCode) => {
    const r = await authApi.register(username, password, inviteCode, clientId());
    applyResult(r);
    set({ identity: r.username, role: roleOf(r.role), loginOpen: false, anonEscaped: false });
    await get().refresh();
  },

  logout: () => {
    setToken('');
    lsRemove('bianque_role');
    lsRemove('bianque_username');
    set({ identity: 'anon', role: 'anonymous', defaultPassword: false });
    void get().refresh();
  },

  setLoginOpen: (open) => set({ loginOpen: open }),
  // 关闭登录框=选择暂不登录：闩住 401 自动弹起（轮询每 10s 一次 401，无闩则登录框
  // 关掉又被拉起死循环——2026-09-22 215 开鉴权首日实弹）。登录/注册成功自动清闩。
  setAnonEscaped: (v) => set({ anonEscaped: v }),
  setDefaultPassword: (v) => set({ defaultPassword: v }),
}));
