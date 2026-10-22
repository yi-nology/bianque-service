// 页面标题行（octop PageShell 标题行契约，PageShell.tsx:77-92 / :139-172）：
// 桌面端**没有全局顶栏**——页头是每个页面自己的标题行：主标题 20px/600 + 副标题
// 13px 次级色（距标题 4px），右侧是动作槽（身份徽标 / 退出 / 登录）。
// 会话选中态不渲染本行——SessionHeader 即该视图的页头（标题+元信息一体，不重复占行），
// SSE 断连指示随选中会话挂在 SessionHeader；此处只在无选中场景兜底展示资产页断连。
import { Button, Tag, Tooltip } from 'antd';
import { useEffect, useState } from 'react';
import { routeLabel, SETTINGS_TAB_KEYS, VIEW_SUBTITLES } from '../../routes';
import { useAuthStore } from '../../store/authStore';
import { ConnectionChip } from '../shared/ConnectionChip';
import type { AssetView } from '../../store/assetNavStore';

// 设置页资产段标题（批次一百二十五）：资产 Tab 只变 hash 不变 view（assetNav 停在
// settings），标题要跟随 tab——本组件自听 hashchange 读 ?tab= 换算标签。
function readSettingsTabLabel(): string | null {
  const m = window.location.hash.match(/[?&]tab=([a-z]+)/);
  const k = m?.[1];
  return k && (SETTINGS_TAB_KEYS as readonly string[]).includes(k) ? routeLabel(k as AssetView) : null;
}

export function TopBar({ view, showDisconnect }: { view: AssetView; showDisconnect: boolean }) {
  const identity = useAuthStore((s) => s.identity);
  const role = useAuthStore((s) => s.role);
  const remaining = useAuthStore((s) => s.remaining);
  const defaultPassword = useAuthStore((s) => s.defaultPassword);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const logout = useAuthStore((s) => s.logout);
  const loggedIn = role === 'admin' || role === 'user';
  const [settingsTabLabel, setSettingsTabLabel] = useState<string | null>(readSettingsTabLabel);
  useEffect(() => {
    const onHash = () => setSettingsTabLabel(readSettingsTabLabel());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  const title =
    view === 'sessions'
      ? '会话'
      : view === 'settings' && settingsTabLabel
        ? `设置 · ${settingsTabLabel}`
        : routeLabel(view);
  const subtitle = view === 'settings' && settingsTabLabel ? '平台配置' : VIEW_SUBTITLES[view];

  return (
    <div className="page-title-row">
      <div className="page-title-block">
        <div className="page-title-head">
          <h1 className="page-title">{title}</h1>
          {showDisconnect && <ConnectionChip />}
        </div>
        {subtitle && <div className="page-subtitle">{subtitle}</div>}
      </div>
      <div className="page-title-actions">
        {loggedIn ? (
          <>
            {role === 'admin' && <Tag color="gold">ADMIN</Tag>}
            {defaultPassword && (
              <Tooltip title="当前为初始口令，请尽快修改密码">
                <Tag color="red">默认口令</Tag>
              </Tooltip>
            )}
            <span className="page-title-identity">{identity}</span>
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
