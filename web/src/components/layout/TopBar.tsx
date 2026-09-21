// 细顶栏（ChatGPT 式布局壳）：导航已上收左侧栏，顶栏只留当前页名 + 全局异常提示 +
// 身份徽标（spec 2026-09-21：匿名额度可视 / 登录用户名 / ADMIN 徽标 + 登录·退出入口）。
// 会话选中态不渲染本栏——SessionHeader 即该视图的顶栏（标题+元信息一体，不重复占行），
// SSE 断连指示随选中会话挂在 SessionHeader；此处只在无选中场景兜底展示资产页断连。
import { Badge, Button, Tag, Tooltip } from 'antd';
import { routeLabel } from '../../routes';
import { useAuthStore } from '../../store/authStore';
import type { AssetView } from '../../store/assetNavStore';

export function TopBar({ view, showDisconnect }: { view: AssetView; showDisconnect: boolean }) {
  const identity = useAuthStore((s) => s.identity);
  const role = useAuthStore((s) => s.role);
  const remaining = useAuthStore((s) => s.remaining);
  const defaultPassword = useAuthStore((s) => s.defaultPassword);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const logout = useAuthStore((s) => s.logout);
  const loggedIn = role === 'admin' || role === 'user';

  return (
    <div className="topbar">
      <div className="topbar-title">{view === 'sessions' ? '会话' : routeLabel(view)}</div>
      {showDisconnect && (
        <Tooltip title="实时推送未连接，正在自动重试；期间新事件由轮询补齐，不影响使用">
          <Badge status="error" text="连接断开" style={{ fontSize: 12 }} />
        </Tooltip>
      )}
      <div style={{ marginLeft: 'auto', display: 'flex', alignItems: 'center', gap: 8 }}>
        {loggedIn ? (
          <>
            {role === 'admin' && <Tag color="gold">ADMIN</Tag>}
            {defaultPassword && (
              <Tooltip title="当前为初始口令，请尽快修改密码">
                <Tag color="red">默认口令</Tag>
              </Tooltip>
            )}
            <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>{identity}</span>
            <Button size="small" onClick={() => logout()}>
              退出
            </Button>
          </>
        ) : (
          <>
            <Tooltip title="匿名身份按浏览器锚定，会话仅自己可见；每日提问有额度限制，登录后不限">
              <Tag color={remaining === 0 ? 'red' : 'default'}>
                匿名{remaining >= 0 ? `·还可问 ${remaining} 次` : ''}
              </Tag>
            </Tooltip>
            <Button size="small" type="primary" onClick={() => setLoginOpen(true)}>
              登录 / 注册
            </Button>
          </>
        )}
      </div>
    </div>
  );
}
