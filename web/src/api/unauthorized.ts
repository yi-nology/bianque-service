// 401 全局处置（App 挂载时经 setUnauthorizedHandler 注册）：自动弹登录框，但用户
// 关闭后闩住——轮询类请求（会话列表 10s 一次）在未登录态每次都 401，无闩则登录框
// 关掉又被拉起的死循环（2026-09-22 215 开鉴权首日实弹）。
// 闩的释放：登录/注册成功（authStore 内清 anonEscaped）——token 过期后会重新提示；
// 手动入口（TopBar 登录按钮 / AuthModal）不受闩影响。
import { useAuthStore } from '../store/authStore';

export function handleUnauthorized(): void {
  const st = useAuthStore.getState();
  if (!st.loginOpen && !st.anonEscaped) st.setLoginOpen(true);
}
