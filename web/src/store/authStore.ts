// 身份 store（spec 2026-09-21-identity-isolation-accesslog）：当前 viewer 状态 +
// 登录/注册/退出的唯一入口。token 落 localStorage（与手动 JWT 同通道），刷新后
// bootstrap() 经 /auth/me 恢复身份态。
import { create } from 'zustand';
import * as authApi from '../api/auth';
import { clientId, setToken } from '../api/client';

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

function applyResult(r: authApi.LoginResult) {
  setToken(r.token);
  try {
    localStorage.setItem('bianque_role', r.role);
    localStorage.setItem('bianque_username', r.username);
  } catch {
    // 隐私模式等：内存态兜底
  }
}

export const useAuthStore = create<AuthState>((set, get) => ({
  identity: 'anon',
  role: 'anonymous',
  remaining: -1,
  defaultPassword: false,
  loginOpen: false,
  anonEscaped: false,

  // bootstrap App 挂载时调用：有 token→me 恢复身份；无 token→匿名态（含额度可视）。
  bootstrap: async () => {
    try {
      const info = await authApi.me();
      set({ identity: info.identity, role: info.role, remaining: info.remaining });
    } catch {
      // 服务端不可达等：保持匿名缺省，不打断首屏
    }
  },

  // refresh 问答后刷新剩余额度（匿名额度可视）。
  refresh: async () => {
    try {
      const info = await authApi.me();
      set({ identity: info.identity, role: info.role, remaining: info.remaining });
    } catch {
      // 静默：额度展示失败不影响主链路
    }
  },

  login: async (username, password) => {
    const r = await authApi.login(username, password, clientId());
    applyResult(r);
    set({ identity: r.username, role: r.role, defaultPassword: r.default_password, loginOpen: false, anonEscaped: false });
    await get().refresh();
  },

  register: async (username, password, inviteCode) => {
    const r = await authApi.register(username, password, inviteCode, clientId());
    applyResult(r);
    set({ identity: r.username, role: r.role, loginOpen: false, anonEscaped: false });
    await get().refresh();
  },

  logout: () => {
    setToken('');
    try {
      localStorage.removeItem('bianque_role');
      localStorage.removeItem('bianque_username');
    } catch {
      // 忽略
    }
    set({ identity: 'anon', role: 'anonymous', defaultPassword: false });
    void get().refresh();
  },

  setLoginOpen: (open) => set({ loginOpen: open }),
  // 关闭登录框=选择暂不登录：闩住 401 自动弹起（轮询每 10s 一次 401，无闩则登录框
  // 关掉又被拉起死循环——2026-09-22 215 开鉴权首日实弹）。登录/注册成功自动清闩。
  setAnonEscaped: (v) => set({ anonEscaped: v }),
  setDefaultPassword: (v) => set({ defaultPassword: v }),
}));
